package config

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Routes []Route `yaml:"routes"`
}

type Route struct {
	Name        string      `yaml:"name"`
	Match       Match       `yaml:"match"`
	Upstream    Upstream    `yaml:"upstream"`
	Idempotency Idempotency `yaml:"idempotency"`
	Classify    Classify    `yaml:"classify"`
	Probe       *Probe      `yaml:"probe"`
	Resolve     Resolve     `yaml:"resolve"`
	Body        Body        `yaml:"body"`
	Webhook     *Webhook    `yaml:"webhook"`
	path        *regexp.Regexp
}

type Match struct {
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
}

type Upstream struct {
	URL            string        `yaml:"url"`
	Path           string        `yaml:"path"`
	ConnectTimeout time.Duration `yaml:"connect_timeout"`
	Timeout        time.Duration `yaml:"timeout"`
	IdleTimeout    time.Duration `yaml:"idle_timeout"`
	CredentialEnv  string        `yaml:"credential_env"`
	// CredentialScheme is bearer, the default, or basic for a credential in the form user:password.
	CredentialScheme string `yaml:"credential_scheme"`
}

// Webhook receives the final outcome of operations that were once UNKNOWN.
type Webhook struct {
	URL           string `yaml:"url"`
	CredentialEnv string `yaml:"credential_env"`
}

type Idempotency struct {
	Header            string `yaml:"header"`
	Required          bool   `yaml:"required"`
	UpstreamHonorsKey bool   `yaml:"upstream_honors_key"`
}

type Classify struct {
	Success           []int `yaml:"success"`
	DefinitiveFailure []int `yaml:"definitive_failure"`
	Ambiguous         []int `yaml:"ambiguous"`
}

func Load(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer file.Close()
	return Decode(file)
}

func Decode(input io.Reader) (Config, error) {
	var config Config
	decoder := yaml.NewDecoder(input)
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil {
		return Config{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("expected exactly one YAML document")
	}
	if len(config.Routes) == 0 {
		return Config{}, errors.New("at least one route is required")
	}
	names := map[string]bool{}
	for i := range config.Routes {
		route := &config.Routes[i]
		if !routeName.MatchString(route.Name) || names[route.Name] {
			return Config{}, fmt.Errorf("invalid or duplicate route name %q", route.Name)
		}
		names[route.Name] = true
		if err := route.validate(); err != nil {
			return Config{}, fmt.Errorf("route %s: %w", route.Name, err)
		}
	}
	return config, nil
}

var routeName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
var httpToken = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func (r *Route) validate() error {
	if !httpToken.MatchString(r.Match.Method) || r.Match.Path == "" {
		return errors.New("method and path are required")
	}
	path := r.Match.Path
	beforeEnd := strings.TrimSuffix(path, "$")
	escapes := len(beforeEnd) - len(strings.TrimRight(beforeEnd, `\`))
	if !strings.HasPrefix(path, "^") || beforeEnd == path || escapes%2 != 0 {
		return errors.New("match.path must start with ^ and end with an unescaped $")
	}
	var err error
	if r.path, err = regexp.Compile("^(?:" + path + ")$"); err != nil {
		return err
	}
	base, err := url.Parse(r.Upstream.URL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
		return errors.New("upstream URL must be an HTTP origin")
	}
	if r.Upstream.Path != "" {
		path, err := url.Parse(r.Upstream.Path)
		if err != nil || path.Host != "" || path.Scheme != "" || path.RawQuery != "" || path.Fragment != "" ||
			len(path.Path) == 0 || path.Path[0] != '/' || path.RawPath != "" {
			return errors.New("upstream path must be an absolute URL path")
		}
	}
	if r.Upstream.ConnectTimeout <= 0 || r.Upstream.Timeout < r.Upstream.ConnectTimeout {
		return errors.New("require 0 < connect_timeout <= timeout")
	}
	if r.Upstream.IdleTimeout == 0 {
		r.Upstream.IdleTimeout = 30 * time.Second
	}
	if r.Upstream.IdleTimeout < 0 {
		return errors.New("idle_timeout must be positive")
	}
	if scheme := r.Upstream.CredentialScheme; scheme != "" && scheme != "bearer" && scheme != "basic" {
		return fmt.Errorf("unknown credential_scheme %q", scheme)
	}
	if r.Webhook != nil {
		hook, err := url.Parse(r.Webhook.URL)
		if err != nil || hook.Hostname() == "" || (hook.Scheme != "http" && hook.Scheme != "https") || hook.User != nil {
			return errors.New("webhook URL must be an absolute HTTP URL without credentials")
		}
	}
	if r.Idempotency.Header == "" {
		r.Idempotency.Header = "Idempotency-Key"
	}
	if !httpToken.MatchString(r.Idempotency.Header) {
		return errors.New("invalid idempotency header")
	}
	if len(r.Classify.Success) == 0 {
		return errors.New("at least one success status is required")
	}
	statuses := map[int]bool{}
	for _, list := range [][]int{r.Classify.Success, r.Classify.DefinitiveFailure, r.Classify.Ambiguous} {
		for _, status := range list {
			if status < 200 || status > 599 || statuses[status] {
				return fmt.Errorf("invalid or repeated classification for status %d", status)
			}
			statuses[status] = true
		}
	}
	return r.validateResolution()
}

func (r *Route) Matches(request *http.Request) bool {
	return r.Match.Method == request.Method && r.path.MatchString(request.URL.Path)
}
