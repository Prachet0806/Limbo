package probe

import (
	"testing"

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
}
