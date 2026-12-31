package config

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"time"
)

type Probe struct {
	Type                string        `yaml:"type"`
	Method              string        `yaml:"method"`
	URL                 string        `yaml:"url"`
	SettleDelay         time.Duration `yaml:"settle_delay"`
	Attempts            int           `yaml:"attempts"`
	Backoff             Backoff       `yaml:"backoff"`
	Found               MatchJSON     `yaml:"found"`
	Absent              MatchJSON     `yaml:"absent"`
	Absence             string        `yaml:"absence"`
	AbsentConfirmations int           `yaml:"absent_confirmations"`
	RecheckAfter        time.Duration `yaml:"recheck_after"`
}

type Backoff struct {
	Initial time.Duration `yaml:"initial"`
	Max     time.Duration `yaml:"max"`
	Factor  float64       `yaml:"factor"`
	Jitter  float64       `yaml:"jitter"`
}

type MatchJSON struct {
	Status int    `yaml:"status"`
	Path   string `yaml:"jsonpath"`
	Exists *bool  `yaml:"exists"`
	Length *int   `yaml:"length"`
}

type Resolve struct {
	Strategies    []string      `yaml:"strategies"`
	OnAbsent      string        `yaml:"on_absent"`
	MaxReplays    int           `yaml:"max_replays"`
	UnsafeReplay  bool          `yaml:"unsafe_replay"`
	MaxUnknownAge time.Duration `yaml:"max_unknown_age"`
}

type Body struct {
	Store bool          `yaml:"store"`
	TTL   time.Duration `yaml:"ttl"`
	// Headers lists the request headers a replay repeats. They are encrypted with the body.
	Headers []string `yaml:"headers"`
}

var JSONPath = regexp.MustCompile(`^\$(\.[a-zA-Z_][a-zA-Z0-9_-]*|\[[0-9]+\])*$`)
var TemplateVariable = regexp.MustCompile(`\{\{\.(Key|OpID|Route|Attempt|Body(\.[a-zA-Z_][a-zA-Z0-9_-]*)+)\}\}`)

func (r *Route) validateResolution() error {
	if r.Resolve.MaxUnknownAge == 0 {
		r.Resolve.MaxUnknownAge = 15 * time.Minute
	}
	if r.Resolve.OnAbsent == "" {
		r.Resolve.OnAbsent = "fail"
	}
	if r.Body.TTL == 0 {
		// Replays need the body, so this ends them well before a 24-hour upstream forgets the key.
		r.Body.TTL = 12 * time.Hour
	}
	if len(r.Body.Headers) != 0 && !r.Body.Store {
		return errors.New("replay headers require body storage")
	}
	for i, name := range r.Body.Headers {
		name = http.CanonicalHeaderKey(name)
		if !httpToken.MatchString(name) || name == http.CanonicalHeaderKey(r.Idempotency.Header) ||
			slices.Contains([]string{"Authorization", "Proxy-Authorization", "Cookie", "Content-Type"}, name) {
			return fmt.Errorf("header %q cannot be stored for replay", name)
		}
		r.Body.Headers[i] = name
	}
	if len(r.Resolve.Strategies) == 0 {
		r.Resolve.Strategies = []string{"manual"}
	}
	if r.Resolve.MaxUnknownAge < time.Millisecond || r.Body.TTL < time.Millisecond ||
		r.Resolve.MaxReplays < 0 || (r.Resolve.OnAbsent != "fail" && r.Resolve.OnAbsent != "replay") {
		return errors.New("invalid resolution deadline, body TTL, or replay policy")
	}
	seen := map[string]bool{}
	for i, strategy := range r.Resolve.Strategies {
		if seen[strategy] {
			return fmt.Errorf("duplicate resolution strategy %q", strategy)
		}
		seen[strategy] = true
		switch strategy {
		case "key_replay":
			if !r.Idempotency.UpstreamHonorsKey || !r.Body.Store || r.Resolve.MaxReplays < 1 {
				return errors.New("key_replay requires an honoring upstream, stored body and replay budget")
			}
		case "probe":
			if r.Probe == nil {
				return errors.New("probe strategy requires an HTTP probe")
			}
		case "manual":
			if i != len(r.Resolve.Strategies)-1 {
				return errors.New("manual must be the final strategy")
			}
		default:
			return fmt.Errorf("unknown resolution strategy %q", strategy)
		}
	}
	if r.Resolve.OnAbsent == "replay" && (!r.Body.Store || r.Resolve.MaxReplays < 1 ||
		!r.Idempotency.UpstreamHonorsKey && !r.Resolve.UnsafeReplay) {
		return errors.New("replay on absence requires stored body, a replay budget and explicit permission")
	}
	if r.Probe == nil {
		return nil
	}
	return r.Probe.validate(r.Body.Store)
}

func (p *Probe) validate(storeBody bool) error {
	if p.Method == "" {
		p.Method = "GET"
	}
	if p.Absence == "" {
		p.Absence = "unknown"
	}
	if p.AbsentConfirmations == 0 {
		p.AbsentConfirmations = 1
	}
	if (p.Type != "" && p.Type != "http") || (p.Method != "GET" && p.Method != "HEAD") ||
		len(p.URL) == 0 || p.SettleDelay < 0 || p.Attempts < 1 || p.AbsentConfirmations < 1 {
		return errors.New("invalid HTTP probe type, method, timing or attempts")
	}
	for _, character := range TemplateVariable.ReplaceAllString(p.URL, "") {
		if character == '{' || character == '}' {
			return errors.New("unknown probe template variable")
		}
	}
	if !storeBody && regexp.MustCompile(`\{\{\.Body\.`).MatchString(p.URL) {
		return errors.New("body template variables require encrypted body storage")
	}
	if p.Absence != "unknown" && p.Absence != "authoritative" {
		return errors.New("invalid probe absence policy")
	}
	if !p.Found.valid() {
		return errors.New("probe requires a valid found matcher")
	}
	if p.Absence == "authoritative" && (!p.Absent.valid() || p.SettleDelay < time.Millisecond) {
		return errors.New("authoritative absence requires an absent matcher and settle delay")
	}
	// Terminal operations expire after seven days, so a later recheck would find nothing.
	if p.RecheckAfter < 0 || p.RecheckAfter >= 7*24*time.Hour || p.RecheckAfter > 0 && p.Absence != "authoritative" {
		return errors.New("recheck_after requires authoritative absence and must be under seven days")
	}
	b := p.Backoff
	if b.Initial < time.Millisecond || b.Max < b.Initial || math.IsNaN(b.Factor) || math.IsNaN(b.Jitter) ||
		math.IsInf(b.Factor, 0) || b.Factor < 1 || b.Jitter < 0 || b.Jitter > 1 {
		return errors.New("invalid probe backoff")
	}
	return nil
}

func (m MatchJSON) valid() bool {
	return m.Status >= 200 && m.Status <= 599 && JSONPath.MatchString(m.Path) &&
		(m.Exists != nil && m.Length == nil || m.Exists == nil && m.Length != nil && *m.Length >= 0)
}

func (r *Route) ResolutionDelay(strategy int) time.Duration {
	if strategy >= len(r.Resolve.Strategies) || r.Resolve.Strategies[strategy] == "manual" {
		return r.Resolve.MaxUnknownAge
	}
	if r.Resolve.Strategies[strategy] == "probe" {
		return r.Probe.SettleDelay
	}
	return 0
}
