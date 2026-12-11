package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"time"
)

func summarize(path string, out io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var report qualification
	if err := json.NewDecoder(file).Decode(&report); err != nil {
		return err
	}
	fmt.Fprintln(out, "Limbo release benchmark | AOF fsync always")
	fmt.Fprintln(out, "R1: keyed upstream    R2: keyless lookup    R3: no lookup")
	fmt.Fprintln(out, "")
	fmt.Fprintf(out, "%-5s %-5s %8s %12s %12s %12s\n", "Route", "Seed", "Calls", "Naive dupes", "Limbo dupes", "Unresolved")
	for _, withProxy := range report.Cases {
		if withProxy.Client != "C2" {
			continue
		}
		var naive int
		for _, baseline := range report.Cases {
			if baseline.Client == "C0" && baseline.Route == withProxy.Route && baseline.Seed == withProxy.Seed {
				naive = baseline.Duplicates
				break
			}
		}
		fmt.Fprintf(out, "%-5s %-5d %8d %12d %12d %12d\n", withProxy.Route, withProxy.Seed,
			withProxy.Calls, naive, withProxy.Duplicates, withProxy.Unresolved)
	}
	fmt.Fprintf(out, "\nCorrectness gates passed: %t\n", report.CorrectnessPassed)
	fmt.Fprintf(out, "Added happy-path p95: %.2f ms (%.0f RPS target, %.0f ms budget)\n",
		report.HappyPath.AddedP95MS, float64(report.HappyPath.TargetRPS), report.HappyPath.TargetP95MS)
	return nil
}

type distribution struct {
	P50MS float64 `json:"p50_ms"`
	P95MS float64 `json:"p95_ms"`
	P99MS float64 `json:"p99_ms"`
}

func percentiles(samples []time.Duration) distribution {
	if len(samples) == 0 {
		return distribution{}
	}
	slices.Sort(samples)
	at := func(q float64) float64 {
		index := int(math.Ceil(q*float64(len(samples)))) - 1
		return float64(samples[index]) / float64(time.Millisecond)
	}
	return distribution{at(0.50), at(0.95), at(0.99)}
}

type measurement struct {
	Route               string       `json:"route"`
	Seed                uint64       `json:"seed"`
	Client              string       `json:"client"`
	Calls               int          `json:"calls"`
	Applied             int          `json:"applied_operations"`
	Duplicates          int          `json:"duplicate_effects"`
	Unapplied           int          `json:"unapplied_effects"`
	Missing             int          `json:"missing_operations"`
	AppliedUnconfirmed  int          `json:"applied_unconfirmed"`
	InitiallyUnknown    int          `json:"initially_unknown"`
	NonTerminal         int          `json:"non_terminal"`
	Unresolved          int          `json:"unresolved"`
	RecordedReplays     int          `json:"recorded_replays"`
	AdditionalBankSends int          `json:"additional_bank_sends"`
	ProbesPerResolved   float64      `json:"probes_per_resolved"`
	Latency             distribution `json:"request_latency"`
	ResolutionLatency   distribution `json:"resolution_latency"`
	AchievedRPS         float64      `json:"achieved_rps"`
}

type qualification struct {
	Host              string        `json:"benchmark_runtime"`
	Durability        string        `json:"redis_durability"`
	Concurrency       int           `json:"concurrency"`
	CorrectnessPassed bool          `json:"correctness_passed"`
	Cases             []measurement `json:"workload_cases"`
	HappyPath         struct {
		TargetRPS       int          `json:"target_rps"`
		Direct          measurement  `json:"direct"`
		ViaProxy        measurement  `json:"via_proxy"`
		AddedP95MS      float64      `json:"added_p95_ms"`
		TargetP95MS     float64      `json:"target_p95_ms"`
		WriteBatching   bool         `json:"write_batching"`
		RedisBegin      distribution `json:"redis_begin"`
		RedisTransition distribution `json:"redis_transition"`
	} `json:"happy_path"`
}
