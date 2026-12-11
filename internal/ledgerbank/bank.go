package ledgerbank

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type Settings struct {
	Seed            uint64
	HonorKey        bool
	Lookup          bool
	DropPercent     uint64
	RejectPercent   uint64
	Ambiguous       uint64
	Delay           time.Duration
	Jitter          time.Duration
	EnableControls  bool
	CloseConnection bool
}

type Effect struct {
	ID        string `json:"id"`
	ClientRef string `json:"client_ref"`
	Key       string `json:"key"`
	Attempt   int    `json:"attempt"`
}

type Bank struct {
	settings Settings
	mu       sync.Mutex
	effects  []Effect
	requests map[string]int
	keyed    map[string]Effect
	byRef    map[string][]Effect
	probes   map[string]int
	delay    atomic.Int64
}

func New(settings Settings) *Bank {
	bank := &Bank{settings: settings, requests: make(map[string]int), keyed: make(map[string]Effect),
		byRef: make(map[string][]Effect), probes: make(map[string]int)}
	bank.delay.Store(int64(settings.Delay))
	return bank
}

func (b *Bank) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/charges", b.charge)
	if b.settings.Lookup {
		mux.HandleFunc("GET /v1/charges", b.lookup)
	}
	mux.HandleFunc("GET /debug/effects", b.debug)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if b.settings.EnableControls {
		mux.HandleFunc("POST /debug/delay", func(w http.ResponseWriter, r *http.Request) {
			delay, err := time.ParseDuration(r.URL.Query().Get("duration"))
			if err != nil || delay < 0 || delay > time.Minute {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid delay"})
				return
			}
			b.delay.Store(int64(delay))
			w.WriteHeader(http.StatusNoContent)
		})
	}
	if b.settings.CloseConnection {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Connection", "close")
			mux.ServeHTTP(w, r)
		})
	}
	return mux
}

func (b *Bank) charge(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ClientRef string `json:"client_ref"`
	}
	reader := http.MaxBytesReader(w, r.Body, 256<<10)
	if err := json.NewDecoder(reader).Decode(&request); err != nil || request.ClientRef == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "client_ref required"})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	b.mu.Lock()
	b.requests[request.ClientRef]++
	attempt := b.requests[request.ClientRef]
	effect, exists := b.keyed[key]
	if b.settings.HonorKey && key != "" && exists {
		b.mu.Unlock()
		writeJSON(w, http.StatusCreated, effect)
		return
	}
	fault, delay := b.fault(request.ClientRef, attempt)
	if fault == reject {
		b.mu.Unlock()
		writeJSON(w, http.StatusPaymentRequired, map[string]string{"error": "declined"})
		return
	}
	effect = Effect{
		ID: fmt.Sprintf("charge-%d", len(b.effects)+1), ClientRef: request.ClientRef,
		Key: key, Attempt: attempt,
	}
	b.effects = append(b.effects, effect)
	b.byRef[request.ClientRef] = append(b.byRef[request.ClientRef], effect)
	if b.settings.HonorKey && key != "" {
		b.keyed[key] = effect
	}
	b.mu.Unlock()
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
			return
		}
	}
	switch fault {
	case drop:
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	case ambiguous:
		w.WriteHeader(http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusCreated, effect)
	}
}

func (b *Bank) lookup(w http.ResponseWriter, r *http.Request) {
	ref := r.URL.Query().Get("client_ref")
	b.mu.Lock()
	b.probes[ref]++
	matches := append([]Effect{}, b.byRef[ref]...)
	b.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string][]Effect{"data": matches})
}

func (b *Bank) debug(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	effects := append([]Effect{}, b.effects...)
	requests := make(map[string]int, len(b.requests))
	for key, count := range b.requests {
		requests[key] = count
	}
	b.mu.Unlock()
	writeJSON(w, http.StatusOK, struct {
		Effects  []Effect       `json:"effects"`
		Requests map[string]int `json:"requests"`
	}{effects, requests})
}

func (b *Bank) Effects() []Effect {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Effect(nil), b.effects...)
}

func (b *Bank) Counts() (requests, probes map[string]int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return maps.Clone(b.requests), maps.Clone(b.probes)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
