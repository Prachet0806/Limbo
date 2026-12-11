package explore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"limbo/internal/fsm"
	"limbo/internal/ledgerbank"
	"limbo/internal/opstore"
)

type bankSend struct {
	route   string
	key     string
	opID    string
	reason  string
	attempt int
	durable bool
}

type fixture struct {
	store       *opstore.Store
	banks       map[string]*ledgerbank.Bank
	server      *httptest.Server
	policy      string
	client      *http.Client
	seen        map[string]string
	mu          sync.Mutex
	sends       []bankSend
	replayFirst map[string]bool
}

func newFixture(store *opstore.Store, dir string, seed uint64) (*fixture, error) {
	setup := map[string]ledgerbank.Settings{
		"live":      {Seed: seed, HonorKey: true, Lookup: true},
		"probe":     {Seed: seed, Lookup: true, DropPercent: 100},
		"replay":    {Seed: seed, HonorKey: true, Lookup: true},
		"ambiguous": {Seed: seed, HonorKey: true, Lookup: true, Ambiguous: 100},
	}
	f := &fixture{
		store: store, client: &http.Client{Timeout: 500 * time.Millisecond},
		banks: make(map[string]*ledgerbank.Bank), seen: make(map[string]string), replayFirst: make(map[string]bool),
	}
	mux := http.NewServeMux()
	for route, settings := range setup {
		bank := ledgerbank.New(settings)
		f.banks[route] = bank
		handler := bank.Handler()
		mux.HandleFunc("/"+route, func(w http.ResponseWriter, req *http.Request) {
			if req.Method == http.MethodPost && !f.observe(w, req, route) {
				return
			}
			req.URL.Path = "/v1/charges"
			handler.ServeHTTP(w, req)
		})
	}
	f.server = httptest.NewServer(mux)
	f.policy = filepath.Join(dir, "limbo.yaml")
	if err := os.WriteFile(f.policy, []byte(f.config()), 0600); err != nil {
		f.server.Close()
		return nil, err
	}
	return f, nil
}

func (f *fixture) config() string {
	var yaml strings.Builder
	yaml.WriteString("routes:\n")
	for _, route := range []string{"live", "probe", "replay", "ambiguous"} {
		replay := route == "replay"
		onAbsent := "fail"
		maxUnknownAge := 3 * time.Second
		if replay {
			onAbsent = "replay"
			// The ordered replay pair can spend part of the schedule waiting for
			// both a pending stream claim and a replay lease before probing.
			maxUnknownAge = replayFixtureDeadline
		}
		fmt.Fprintf(&yaml, `  - name: %s
    match: {method: POST, path: '^/%s$'}
    upstream: {url: %s, connect_timeout: 100ms, timeout: 300ms}
    idempotency: {required: true, upstream_honors_key: %v}
    classify: {success: [201], definitive_failure: [402], ambiguous: [500]}
    body: {store: %v, ttl: 30s}
    probe:
      url: '/%s?client_ref={{.Key}}'
      settle_delay: 30ms
      attempts: 6
      backoff: {initial: 10ms, max: 40ms, factor: 2}
      found: {status: 200, jsonpath: '$.data[0].id', exists: true}
      absent: {status: 200, jsonpath: '$.data', length: 0}
      absence: authoritative
      absent_confirmations: 2
    resolve: {strategies: [probe, manual], on_absent: %s, max_replays: 1, max_unknown_age: %s}
`, route, route, f.server.URL, route != "probe", replay, route, onAbsent, maxUnknownAge)
	}
	return yaml.String()
}

func (f *fixture) observe(w http.ResponseWriter, req *http.Request, route string) bool {
	key := req.Header.Get("Idempotency-Key")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), time.Second)
	defer cancel()
	op, err := f.store.GetByKey(ctx, route, key)
	f.mu.Lock()
	f.sends = append(f.sends, bankSend{
		route: route, key: key, opID: op.ID, attempt: op.Attempt, reason: op.Reason,
		durable: err == nil && op.State == fsm.Inflight,
	})
	firstReplay := route == "replay" && !f.replayFirst[key]
	if firstReplay {
		f.replayFirst[key] = true
	}
	f.mu.Unlock()
	if firstReplay {
		w.WriteHeader(http.StatusInternalServerError)
	}
	return !firstReplay
}

func (f *fixture) request(ctx context.Context, ch *child, route, key string) (int, error) {
	body, _ := json.Marshal(map[string]string{"client_ref": key})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.url+"/"+route, strings.NewReader(string(body)))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := f.client.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusCreated ||
		resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusConflict {
		f.seen[route+"/"+key] = resp.Header.Get("X-Limbo-Operation-Id")
	}
	return resp.StatusCode, nil
}

func (f *fixture) drive(ctx context.Context, ch *child, p Point, stage int, seed uint64) error {
	step, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var requestErr error
	for request := 1; request <= p.Hit; request++ {
		select {
		case <-ch.done:
			return ch.crashed(p)
		default:
		}
		key := fmt.Sprintf("seed-%d-stage-%d-op-%d", seed, stage, request)
		_, requestErr = f.request(step, ch, p.Route, key)
		if request < p.Hit {
			// Separate hits across completed operations so dispatch cannot batch
			// two requests into one invocation of an asynchronous hook.
			if err := f.waitForOperation(step, ch, p, key); err != nil {
				return err
			}
		}
	}
	select {
	case <-ch.done:
		return ch.crashed(p)
	case <-step.Done():
		return fmt.Errorf("crash point %s never reached hit %d (request error: %v): %s",
			p.Name, p.Hit, requestErr, ch.log.String())
	}
}

func (f *fixture) waitForOperation(ctx context.Context, ch *child, p Point, key string) error {
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		op, err := f.store.GetByKey(ctx, p.Route, key)
		if err == nil && op.State != fsm.Inflight && op.State != fsm.Unknown {
			return nil
		}
		select {
		case <-ch.done:
			return ch.crashed(p)
		case <-ctx.Done():
			return fmt.Errorf("operation %s did not settle before the next %s hit: %w",
				key, p.Name, ctx.Err())
		case <-poll.C:
		}
	}
}
