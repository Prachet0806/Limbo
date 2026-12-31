package probe

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"limbo/internal/config"
	"limbo/internal/opstore"
)

func TestTemplatePreservesOriginAndEscapesValues(t *testing.T) {
	op := opstore.Operation{Key: "x&extra=1#fragment", Attempt: 2}
	const origin = "https://bank.example"
	targetURL, err := target(origin, "/lookup?key={{.Key}}&amount={{.Body.data.amount}}&attempt={{.Attempt}}",
		op, []byte(`{"data":{"amount":100}}`))
	if err != nil {
		t.Fatal(err)
	}
	query := targetURL.Query()
	if targetURL.Host != "bank.example" || targetURL.Fragment != "" || len(query) != 3 ||
		query.Get("key") != op.Key || query.Get("amount") != "100" || query.Get("attempt") != "2" {
		t.Fatalf("template produced %s", targetURL)
	}
	for _, invalid := range []string{"//outside.example/lookup", "http://bank.example/lookup", "https://bank.example:443/lookup"} {
		if _, err := target(origin, invalid, op, nil); err == nil {
			t.Errorf("unexpectedly accepted %q", invalid)
		}
	}
	for _, key := range []string{".", ".."} {
		if got, err := target(origin, "/v1/charges/{{.Key}}", opstore.Operation{Key: key}, nil); err == nil {
			t.Errorf("key %q produced %s", key, got)
		}
	}
	if got, err := target(origin, "/v1/charges?ref={{.Key}}", opstore.Operation{Key: ".."}, nil); err != nil || got.Query().Get("ref") != ".." {
		t.Errorf("query key produced %v, %v", got, err)
	}
}

// A wrong "absent" lets Limbo resend, so anything unclear must be indeterminate.
func TestRunClassifiesLookup(t *testing.T) {
	yes, empty := true, 0
	for _, tt := range []struct {
		name, absence string
		status        int
		body          string
		want          Result
	}{
		{"found", "authoritative", 200, `{"data":[{"id":"1"}]}`, Found},
		{"authoritative absence", "authoritative", 200, `{"data":[]}`, Absent},
		{"absence not trusted", "unknown", 200, `{"data":[]}`, Indeterminate},
		{"error status with empty data", "authoritative", 500, `{"data":[]}`, Indeterminate},
		{"missing field", "authoritative", 200, `{}`, Indeterminate},
		{"null data", "authoritative", 200, `{"data":null}`, Indeterminate},
		{"truncated JSON", "authoritative", 200, `{"data":[`, Indeterminate},
		{"oversized body", "authoritative", 200, `{"data":[]}` + strings.Repeat(" ", 1<<20), Indeterminate},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer bank.Close()
			route := &config.Route{
				Upstream: config.Upstream{URL: bank.URL},
				Probe: &config.Probe{
					Method: http.MethodGet, URL: "/charges", Absence: tt.absence,
					Found:  config.MatchJSON{Status: 200, Path: "$.data[0].id", Exists: &yes},
					Absent: config.MatchJSON{Status: 200, Path: "$.data", Length: &empty},
				},
			}
			if got := Run(t.Context(), route, bank.Client(), opstore.Operation{}, nil); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
			route.Upstream.CredentialEnv = "LIMBO_TEST_UNSET_CREDENTIAL"
			if got := Run(t.Context(), route, bank.Client(), opstore.Operation{}, nil); got != Indeterminate {
				t.Fatalf("missing credential gave %s", got)
			}
		})
	}
}

func TestAuthorizeSchemes(t *testing.T) {
	for _, tt := range []struct {
		scheme, credential, want string
		ok                       bool
	}{
		{"", "token", "Bearer token", true},
		{"basic", "user:pass:word", "Basic dXNlcjpwYXNzOndvcmQ=", true},
		{"basic", "no-password", "", false},
	} {
		t.Setenv("LIMBO_TEST_CREDENTIAL", tt.credential)
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		ok := Authorize(request, &config.Route{Upstream: config.Upstream{
			CredentialEnv: "LIMBO_TEST_CREDENTIAL", CredentialScheme: tt.scheme}})
		if got := request.Header.Get("Authorization"); ok != tt.ok || got != tt.want {
			t.Errorf("scheme %q gave %q, %v", tt.scheme, got, ok)
		}
	}
}
