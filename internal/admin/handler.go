package admin

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

type API struct {
	store *opstore.Store
	token string
}

// New serves the operator API. A non-empty statusToken can only read single operations.
func New(store *opstore.Store, token, statusToken string, routes ...string) http.Handler {
	api := &API{store: store, token: token}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/operations", api.list)
	mux.HandleFunc("GET /v1/operations/{id}", api.get)
	mux.HandleFunc("POST /v1/operations/{id}/resolve", api.resolve)
	mux.HandleFunc("POST /v1/reconcile", api.reconcile)
	mux.HandleFunc("GET /v1/ledger", api.ledger)
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		var payload strings.Builder
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := store.WriteMetrics(ctx, &payload, routes); err != nil {
			jsonError(w, "store_unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = io.WriteString(w, payload.String())
	})
	status := http.NewServeMux()
	status.HandleFunc("GET /v1/operations/{id}", api.status)
	health := http.NewServeMux()
	health.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	health.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
		defer cancel()
		if err := store.Ping(ctx); err != nil {
			jsonError(w, "store_unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	health.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credential, present := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case present && matches(credential, api.token):
			mux.ServeHTTP(w, r)
		case present && matches(credential, statusToken):
			status.ServeHTTP(w, r)
		default:
			jsonError(w, "unauthorized", http.StatusUnauthorized)
		}
	}))
	return health
}

func matches(credential, token string) bool {
	return token != "" && subtle.ConstantTimeCompare([]byte(credential), []byte(token)) == 1
}

func (a *API) resolve(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		jsonError(w, "invalid_decision", http.StatusBadRequest)
		return
	}
	var extra any
	input.Reason = strings.TrimSpace(input.Reason)
	if !errors.Is(decoder.Decode(&extra), io.EOF) || input.Reason == "" || len(input.Reason) > 512 {
		jsonError(w, "invalid_decision", http.StatusBadRequest)
		return
	}
	if input.Outcome != "confirmed" && input.Outcome != "failed" {
		jsonError(w, "invalid_decision", http.StatusBadRequest)
		return
	}
	operation, err := a.store.Get(r.Context(), r.PathValue("id"))
	if err == nil {
		err = a.decide(r.Context(), operation, input.Outcome, input.Reason)
	}
	if err != nil {
		code, status := failure(err)
		jsonError(w, code, status)
		return
	}
	a.get(w, r)
}

// decide records an operator decision. The outcome must be "confirmed" or "failed".
func (a *API) decide(ctx context.Context, operation opstore.Operation, outcome, reason string) error {
	if operation.State != fsm.Unknown && operation.State != fsm.Unresolved {
		return opstore.ErrStale
	}
	event, status := fsm.ManualConfirm, http.StatusOK
	if outcome == "failed" {
		event, status = fsm.ManualFail, http.StatusConflict
	}
	body, _ := json.Marshal(map[string]string{"operation_id": operation.ID, "outcome": outcome})
	response := &opstore.Response{Status: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}
	_, err := a.store.Change(ctx, operation, event, "manual_decision", "manual", response,
		opstore.Options{Actor: "admin-token", Note: reason})
	return err
}

func failure(err error) (string, int) {
	switch {
	case errors.Is(err, opstore.ErrNotFound):
		return "operation_not_found", http.StatusNotFound
	case errors.Is(err, opstore.ErrStale):
		return "operation_already_decided", http.StatusConflict
	default:
		return "store_unavailable", http.StatusServiceUnavailable
	}
}

func (a *API) ledger(w http.ResponseWriter, r *http.Request) {
	since := time.Hour
	if raw := r.URL.Query().Get("since"); raw != "" {
		duration, err := time.ParseDuration(raw)
		if err != nil || duration <= 0 || duration > 30*24*time.Hour {
			jsonError(w, "invalid_since", http.StatusBadRequest)
			return
		}
		since = duration
	}
	counts, err := a.store.Ledger(r.Context(), since)
	if err != nil {
		jsonError(w, "store_unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": counts, "window": since.String(), "resolution": "creation_hour"})
}

// status omits the history, which can hold operator notes.
func (a *API) status(w http.ResponseWriter, r *http.Request) {
	operation, err := a.store.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		code, status := failure(err)
		jsonError(w, code, status)
		return
	}
	writeJSON(w, http.StatusOK, operation)
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	operation, err := a.store.Get(r.Context(), id)
	if errors.Is(err, opstore.ErrNotFound) {
		jsonError(w, "operation_not_found", http.StatusNotFound)
		return
	}
	if err != nil {
		jsonError(w, "store_unavailable", http.StatusServiceUnavailable)
		return
	}
	history, err := a.store.History(r.Context(), id)
	if err != nil {
		jsonError(w, "store_unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		opstore.Operation
		History []map[string]any `json:"history"`
	}{operation, history})
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit := 50
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			jsonError(w, "invalid_limit", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	state := fsm.State(strings.ToUpper(query.Get("state")))
	switch state {
	case "", fsm.Confirmed, fsm.Failed, fsm.Inflight, fsm.Unknown, fsm.Unresolved:
	default:
		jsonError(w, "invalid_state", http.StatusBadRequest)
		return
	}
	operations, err := a.store.List(r.Context(), state, query.Get("route"), limit)
	if err != nil {
		jsonError(w, "store_unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]opstore.Operation{"operations": operations})
}

func jsonError(w http.ResponseWriter, code string, status int) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"code": code, "message": strings.ReplaceAll(code, "_", " "), "operation_id": "", "retryable": false,
	}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
