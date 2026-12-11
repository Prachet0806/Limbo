package ledgerbank_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"limbo/internal/ledgerbank"
	"limbo/internal/workload"
)

func TestSeededBaseline(t *testing.T) {
	for _, keyed := range []bool{false, true} {
		name := "naive"
		if keyed {
			name = "keyed"
		}
		t.Run(name, func(t *testing.T) {
			bank := httptest.NewServer(ledgerbank.New(ledgerbank.Settings{
				Seed: 11, HonorKey: true, Lookup: true, DropPercent: 10, RejectPercent: 2,
			}).Handler())
			defer bank.Close()
			settings := workload.Settings{
				URL: bank.URL + "/v1/charges", Prefix: "m0-", Calls: 500,
				Concurrency: 8, Retries: 1, Keyed: keyed, Timeout: time.Second,
			}
			results, err := workload.Run(t.Context(), settings)
			if err != nil {
				t.Fatal(err)
			}
			counts, err := workload.Count(t.Context(), http.DefaultClient, bank.URL+"/debug/effects", results)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%+v", counts)
			if keyed && counts.DuplicateEffects != 0 || !keyed && counts.DuplicateEffects == 0 {
				t.Fatalf("unexpected duplicate count: %d", counts.DuplicateEffects)
			}
		})
	}
}
