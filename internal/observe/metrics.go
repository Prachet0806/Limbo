package observe

import (
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

type series struct {
	name   string
	labels string
}

type histogram struct {
	count int64
	total float64
	bins  [len(buckets)]int64
}

var buckets = [...]float64{.001, .003, .005, .01, .025, .05, .1, .25, .5, 1, 3, 10, 30, 60, 300, 900}

func (h *histogram) add(value float64) {
	h.count++
	h.total += value
	for i, limit := range buckets {
		if value <= limit {
			h.bins[i]++
		}
	}
}

type Registry struct {
	log   *slog.Logger
	mu    sync.Mutex
	count map[series]int64
	hist  map[series]histogram
}

func New(logger *slog.Logger) *Registry {
	return &Registry{log: logger, count: make(map[series]int64), hist: make(map[series]histogram)}
}

func (r *Registry) Increment(name string, labels ...string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.count[series{name, labelSet(labels)}]++
	r.mu.Unlock()
}

func (r *Registry) Observe(name string, elapsed time.Duration, labels ...string) {
	if r == nil {
		return
	}
	key := series{name, labelSet(labels)}
	r.mu.Lock()
	h := r.hist[key]
	h.add(max(elapsed.Seconds(), 0))
	r.hist[key] = h
	r.mu.Unlock()
}

type Transition struct {
	ID, Route, From, To, Reason, By string
	Attempt, Version                int
	UnknownSince                    int64
}

func (r *Registry) Transition(event Transition) {
	if r == nil {
		return
	}
	if r.log != nil {
		r.log.Info("operation transition", "op_id", event.ID, "route", event.Route,
			"attempt", event.Attempt, "from", event.From, "to", event.To,
			"reason", event.Reason, "version", event.Version, "resolved_by", event.By)
	}
	switch event.To {
	case "CONFIRMED", "FAILED", "UNRESOLVED":
		r.Increment("limbo_operations_total", "route", event.Route, "final_state", strings.ToLower(event.To))
		if event.UnknownSince > 0 {
			r.Observe("limbo_resolution_seconds", time.Since(time.UnixMilli(event.UnknownSince)),
				"route", event.Route, "resolved_by", event.By)
		}
	}
}

type Unknown struct {
	Route string
	Age   time.Duration
}

var kinds = []struct{ name, kind string }{
	{"limbo_operations_total", "counter"},
	{"limbo_unknown_current", "gauge"},
	{"limbo_unknown_age_seconds", "histogram"},
	{"limbo_unresolved_current", "gauge"},
	{"limbo_resolution_seconds", "histogram"},
	{"limbo_probe_total", "counter"},
	{"limbo_replay_total", "counter"},
	{"limbo_dedupe_hits_total", "counter"},
	{"limbo_added_latency_seconds", "histogram"},
	{"limbo_redis_errors_total", "counter"},
}

func (r *Registry) Write(w io.Writer, routes []string, active []Unknown, unresolved map[string]int64) error {
	counter := make(map[series]int64)
	hist := make(map[series]histogram)
	if r != nil {
		r.mu.Lock()
		for key, value := range r.count {
			counter[key] = value
		}
		for key, value := range r.hist {
			hist[key] = value
		}
		r.mu.Unlock()
	}
	for _, route := range routes {
		label := labelSet([]string{"route", route})
		counter[series{"limbo_unknown_current", label}] = 0
		hist[series{"limbo_unknown_age_seconds", label}] = histogram{}
	}
	for route, count := range unresolved {
		counter[series{"limbo_unresolved_current", labelSet([]string{"route", route})}] = count
	}
	for _, item := range active {
		label := labelSet([]string{"route", item.Route})
		counter[series{"limbo_unknown_current", label}]++
		key := series{"limbo_unknown_age_seconds", label}
		h := hist[key]
		h.add(max(item.Age.Seconds(), 0))
		hist[key] = h
	}
	var result strings.Builder
	for _, metric := range kinds {
		fmt.Fprintf(&result, "# TYPE %s %s\n", metric.name, metric.kind)
		var values []string
		for key := range counter {
			if key.name == metric.name {
				values = append(values, key.labels)
			}
		}
		for key := range hist {
			if key.name == metric.name {
				values = append(values, key.labels)
			}
		}
		sort.Strings(values)
		for _, labels := range values {
			key := series{metric.name, labels}
			if h, ok := hist[key]; ok {
				for i, limit := range buckets {
					fmt.Fprintf(&result, "%s_bucket{%s,le=\"%g\"} %d\n", key.name, labels, limit, h.bins[i])
				}
				fmt.Fprintf(&result, "%s_bucket{%s,le=\"+Inf\"} %d\n", key.name, labels, h.count)
				fmt.Fprintf(&result, "%s_sum{%s} %g\n%s_count{%s} %d\n", key.name, labels, h.total, key.name, labels, h.count)
			} else {
				fmt.Fprintf(&result, "%s{%s} %d\n", key.name, labels, counter[key])
			}
		}
	}
	_, err := io.WriteString(w, result.String())
	return err
}

func labelSet(labels []string) string {
	var result strings.Builder
	for i := 0; i+1 < len(labels); i += 2 {
		if i != 0 {
			result.WriteByte(',')
		}
		fmt.Fprintf(&result, "%s=%q", labels[i], labels[i+1])
	}
	return result.String()
}
