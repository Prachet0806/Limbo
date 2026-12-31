package config

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRoutePathRequiresWholePathMatch(t *testing.T) {
	route := Route{
		Match:    Match{Method: http.MethodPost},
		Upstream: Upstream{URL: "http://localhost", Timeout: time.Second, ConnectTimeout: time.Second},
		Classify: Classify{Success: []int{http.StatusCreated}},
	}
	for _, path := range []string{`/charge$`, `^/charge`, `^/charge\$`} {
		route.Match.Path = path
		if err := route.validate(); err == nil {
			t.Errorf("accepted unanchored pattern %q", path)
		}
	}
	route.Match.Path = `^/charge|/booking$`
	if err := route.validate(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/charge/extra", "/other/booking"} {
		if route.Matches(httptest.NewRequest(http.MethodPost, path, nil)) {
			t.Errorf("partially matched %s", path)
		}
	}
	for _, path := range []string{"/charge", "/booking"} {
		if !route.Matches(httptest.NewRequest(http.MethodPost, path, nil)) {
			t.Errorf("did not match %s", path)
		}
	}
}

const validPolicy = `routes:
  - name: charge
    match: {method: POST, path: '^/charge$'}
    upstream: {url: 'http://bank', connect_timeout: 1s, timeout: 2s}
    idempotency: {upstream_honors_key: true}
    classify: {success: [201], definitive_failure: [402]}
    body: {store: true}
    probe:
      url: '/charges?ref={{.Key}}'
      settle_delay: 100ms
      attempts: 3
      backoff: {initial: 50ms, max: 1s, factor: 2, jitter: 0.1}
      found: {status: 200, jsonpath: '$.data[0].id', exists: true}
      absent: {status: 200, jsonpath: '$.data', length: 0}
      absence: authoritative
    resolve: {strategies: [key_replay, probe, manual], on_absent: replay, max_replays: 1}
`

func TestDecodeRejectsUnsafePolicies(t *testing.T) {
	if _, err := Decode(strings.NewReader(validPolicy)); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	if _, err := Load("../../deploy/compose/limbo.yaml"); err != nil {
		t.Fatalf("shipped Compose policy rejected: %v", err)
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"misspelled field", "max_replays", "max_replay", "max_replay not found"},
		{"second document", "routes:", "---\nroutes: []\n---\nroutes:", "exactly one YAML document"},
		{"route name", "name: charge", "name: 'a:b'", "invalid or duplicate route name"},
		{"upstream with path", "http://bank", "http://bank/v1", "must be an HTTP origin"},
		{"timeout below connect", "timeout: 2s", "timeout: 500ms", "connect_timeout <= timeout"},
		{"status in two classes", "[402]", "[201]", "repeated classification for status 201"},
		{"key replay without honored key", "upstream_honors_key: true", "upstream_honors_key: false", "key_replay requires"},
		{"key replay without body", "store: true", "store: false", "key_replay requires"},
		{"manual before probe", "[key_replay, probe, manual]", "[manual, probe]", "manual must be the final strategy"},
		{"repeated strategy", "[key_replay, probe, manual]", "[probe, probe]", "duplicate resolution strategy"},
		{"unknown template variable", "{{.Key}}", "{{.Secret}}", "unknown probe template variable"},
		{"absence without settle delay", "settle_delay: 100ms", "settle_delay: 0s", "authoritative absence requires"},
		{"negative idle timeout", "timeout: 2s", "timeout: 2s, idle_timeout: -1s", "idle_timeout must be positive"},
		{"unknown credential scheme", "timeout: 2s", "timeout: 2s, credential_scheme: digest", "unknown credential_scheme"},
		{"stored credential header", "store: true", "store: true, headers: [authorization]", "cannot be stored for replay"},
		{"recheck without authoritative absence", "absence: authoritative", "recheck_after: 1m", "recheck_after requires"},
		{"recheck after expiry", "absence: authoritative", "absence: authoritative\n      recheck_after: 168h", "recheck_after requires"},
		{"relative webhook", "    resolve:", "    webhook: {url: /hook}\n    resolve:", "webhook URL must be"},
		{"jitter above one", "jitter: 0.1", "jitter: 1.1", "invalid probe backoff"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := strings.Replace(validPolicy, tt.old, tt.new, 1)
			if source == validPolicy {
				t.Fatalf("policy does not contain %q", tt.old)
			}
			if _, err := Decode(strings.NewReader(source)); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got error %v, want %q", err, tt.want)
			}
		})
	}

	// An unkeyed replay can duplicate the effect, so it needs explicit permission.
	unkeyed := strings.NewReplacer("upstream_honors_key: true", "upstream_honors_key: false",
		"[key_replay, probe, manual]", "[probe, manual]").Replace(validPolicy)
	if _, err := Decode(strings.NewReader(unkeyed)); err == nil || !strings.Contains(err.Error(), "explicit permission") {
		t.Fatalf("unkeyed replay without permission: %v", err)
	}
	allowed := strings.Replace(unkeyed, "max_replays: 1", "max_replays: 1, unsafe_replay: true", 1)
	if _, err := Decode(strings.NewReader(allowed)); err != nil {
		t.Fatalf("explicitly permitted replay rejected: %v", err)
	}
}
