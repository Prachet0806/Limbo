package proxy

import (
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"limbo/internal/config"
	"limbo/internal/failpoint"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

type Handler struct {
	store      *opstore.Store
	routes     []config.Route
	clients    []*http.Client
	statusBase string
	cipher     cipher.AEAD
}

func New(routes []config.Route, store *opstore.Store, statusBase string, aead cipher.AEAD) *Handler {
	handler := &Handler{store: store, routes: routes, statusBase: strings.TrimRight(statusBase, "/"), cipher: aead}
	for i := range routes {
		handler.clients = append(handler.clients, RouteClient(&routes[i]))
	}
	return handler
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	id := opstore.NewID()
	var route *config.Route
	var client *http.Client
	for i := range h.routes {
		if h.routes[i].Matches(r) {
			route, client = &h.routes[i], h.clients[i]
			break
		}
	}
	w.Header().Set("X-Limbo-Operation-Id", id)
	if route == nil {
		writeError(w, id, "no_matching_route", http.StatusNotFound, false)
		return
	}
	key := r.Header.Get(route.Idempotency.Header)
	if len(key) > 1024 || len(r.Header.Values(route.Idempotency.Header)) > 1 {
		writeError(w, id, "invalid_idempotency_key", http.StatusBadRequest, false)
		return
	}
	if key == "" && route.Idempotency.Required {
		writeError(w, id, "missing_idempotency_key", http.StatusBadRequest, false)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, requestLimit))
	if err != nil {
		w.Header().Set("X-Limbo-Outcome", "not_sent")
		var limitError *http.MaxBytesError
		if errors.As(err, &limitError) {
			writeError(w, id, "body_too_large", http.StatusRequestEntityTooLarge, true)
		} else {
			writeError(w, id, "request_body_unreadable", http.StatusBadRequest, true)
		}
		return
	}
	hash := requestHash(r, body)
	lease := route.Upstream.Timeout + time.Second
	encrypted, err := h.replayBody(route, id, r, body)
	if err != nil {
		w.Header().Set("X-Limbo-Outcome", "not_sent")
		writeError(w, id, "body_storage_unavailable", http.StatusServiceUnavailable, true)
		return
	}
	var response *opstore.Response
	var forwardErr error
	if failpoint.Mutant("persist_after_send") {
		response, forwardErr = Forward(r.Context(), route, client, r, body)
		failpoint.Hit("after_response_before_persist")
	}
	// Redis can apply begin after the caller gives up, so a client disconnect
	// must not turn a durable record into an operation that is never sent.
	beginCtx, cancelBegin := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancelBegin()
	operation, created, err := h.store.Begin(beginCtx, id, route.Name, key, hash, lease, encrypted)
	if errors.Is(err, opstore.ErrMismatch) {
		w.Header().Set("X-Limbo-Operation-Id", operation.ID)
		writeError(w, operation.ID, "key_reuse_mismatch", http.StatusUnprocessableEntity, false)
		return
	}
	if err != nil {
		w.Header().Set("X-Limbo-Outcome", "not_sent")
		writeError(w, id, "store_unavailable", http.StatusServiceUnavailable, true)
		return
	}
	setOperationHeaders(w, operation)
	if created {
		failpoint.Hit("after_op_created")
	}
	if !created {
		if operation.State != fsm.Failed || operation.Reason != "not_applied" {
			h.existing(w, r, operation)
			return
		}
		encrypted, err := h.replayBody(route, operation.ID, r, body)
		if err != nil {
			h.pending(w, r, operation.ID)
			return
		}
		reopened, err := h.store.Reopen(r.Context(), operation, lease, encrypted)
		if err != nil {
			if latest, err := h.store.Get(r.Context(), operation.ID); err == nil {
				h.existing(w, r, latest)
				return
			}
			h.pending(w, r, operation.ID)
			return
		}
		operation = reopened
		setOperationHeaders(w, operation)
	}
	failpoint.Hit("after_inflight_before_send")
	beforeUpstream := time.Now()
	if !failpoint.Mutant("persist_after_send") {
		// Once Redis has accepted the operation, the route timeout governs its
		// lifetime even when the caller disconnects before receiving the result.
		response, forwardErr = Forward(context.WithoutCancel(r.Context()), route, client, r, body)
	}
	upstreamDuration := time.Since(beforeUpstream)
	if response != nil {
		failpoint.Hit("after_response_before_persist")
	}
	event, reason, outcome := Classify(route, response, forwardErr)
	if event == fsm.Ambiguous && failpoint.Mutant("timeout_is_failure") {
		event, reason = fsm.NotApplied, "not_applied"
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	if event == fsm.Ambiguous {
		response = nil
	}
	updated, persistErr := h.store.Change(ctx, operation, event, reason, "live", response, opstore.Options{
		MaxAgeMS: route.Resolve.MaxUnknownAge.Milliseconds(), DelayMS: route.ResolutionDelay(0).Milliseconds(),
	})
	h.store.Metrics().Observe("limbo_added_latency_seconds", time.Since(started)-upstreamDuration, "route", route.Name)
	if persistErr == nil && event == fsm.Ambiguous {
		failpoint.Hit("after_unknown_before_enqueue")
		_ = h.store.Schedule(ctx, updated)
	}
	if event == fsm.NotApplied {
		w.Header().Set("X-Limbo-Outcome", "not_sent")
		writeError(w, operation.ID, "upstream_not_reached", http.StatusServiceUnavailable, true)
		return
	}
	if persistErr != nil || event == fsm.Ambiguous {
		h.pending(w, r, operation.ID)
		return
	}
	if event == fsm.Success {
		failpoint.Hit("after_confirmed_before_client_write")
	}
	w.Header().Set("X-Limbo-Resolved-By", "live")
	writeResponse(w, response, outcome)
}

func (h *Handler) replayBody(route *config.Route, id string, request *http.Request, body []byte) (opstore.BodyInput, error) {
	if !route.Body.Store {
		return opstore.BodyInput{}, nil
	}
	return opstore.EncryptBody(h.cipher, id, opstore.ReplayRequest{
		Path: request.URL.Path, RawPath: request.URL.RawPath, RawQuery: request.URL.RawQuery,
		ContentType: request.Header.Get("Content-Type"), Headers: replayHeaders(route, request), Body: body,
	}, route.Body.TTL)
}

func replayHeaders(route *config.Route, request *http.Request) http.Header {
	headers := make(http.Header)
	for _, name := range route.Body.Headers {
		if values := request.Header.Values(name); len(values) != 0 {
			headers[name] = values
		}
	}
	return headers
}

func setOperationHeaders(w http.ResponseWriter, operation opstore.Operation) {
	w.Header().Set("X-Limbo-Operation-Id", operation.ID)
	w.Header().Set("X-Limbo-Attempt", strconv.Itoa(operation.Attempt))
}

func (h *Handler) existing(w http.ResponseWriter, r *http.Request, operation opstore.Operation) {
	setOperationHeaders(w, operation)
	switch operation.State {
	case fsm.Confirmed, fsm.Failed:
		response, err := operation.Response()
		if err != nil || response == nil {
			if operation.Reason == "not_applied" {
				w.Header().Set("X-Limbo-Outcome", "not_sent")
				writeError(w, operation.ID, "upstream_not_reached", http.StatusServiceUnavailable, true)
				return
			}
			h.unknown(w, operation.ID)
			return
		}
		outcome := "confirmed"
		if operation.State == fsm.Failed {
			outcome = "failed"
		}
		w.Header().Set("X-Limbo-Replayed", "true")
		w.Header().Set("X-Limbo-Resolved-By", operation.ResolvedBy)
		writeResponse(w, response, outcome)
	case fsm.Unresolved:
		w.Header().Set("X-Limbo-Outcome", "unresolved")
		writeError(w, operation.ID, "operation_unresolved", http.StatusConflict, false)
	default:
		h.pending(w, r, operation.ID)
	}
}

func (h *Handler) pending(w http.ResponseWriter, r *http.Request, id string) {
	wait := preferWait(r.Header.Values("Prefer"))
	if wait > 0 {
		w.Header().Set("Preference-Applied", "wait")
		ctx, cancel := context.WithTimeout(r.Context(), wait)
		defer cancel()
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for ctx.Err() == nil {
			operation, err := h.store.Get(ctx, id)
			if err != nil {
				break
			}
			switch operation.State {
			case fsm.Confirmed, fsm.Failed, fsm.Unresolved:
				h.existing(w, r, operation)
				return
			}
			select {
			case <-ctx.Done():
			case <-ticker.C:
			}
		}
	}
	h.unknown(w, id)
}

func preferWait(values []string) time.Duration {
	for _, entry := range values {
		for _, preference := range strings.Split(entry, ",") {
			key, value, found := strings.Cut(strings.TrimSpace(preference), "=")
			if found && strings.EqualFold(strings.TrimSpace(key), "wait") {
				if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && seconds > 0 {
					return time.Duration(min(seconds, 5)) * time.Second
				}
			}
		}
	}
	return 0
}

func requestHash(request *http.Request, body []byte) string {
	hash := sha256.New()
	for _, field := range []string{request.Method, request.URL.RequestURI(), request.Header.Get("Content-Type")} {
		hash.Write([]byte(field))
		hash.Write([]byte{0})
	}
	hash.Write(body)
	return hex.EncodeToString(hash.Sum(nil))
}

func Classify(route *config.Route, response *opstore.Response, err error) (fsm.Event, string, string) {
	switch {
	case errors.Is(err, errNotConnected):
		return fsm.NotApplied, "not_applied", "not_sent"
	case err != nil:
		return fsm.Ambiguous, "transport_error", "unknown"
	case slices.Contains(route.Classify.Success, response.Status):
		return fsm.Success, "success", "confirmed"
	case slices.Contains(route.Classify.DefinitiveFailure, response.Status):
		return fsm.Rejection, "definitive_reject", "failed"
	default:
		return fsm.Ambiguous, "ambiguous_status", "unknown"
	}
}

func (h *Handler) unknown(w http.ResponseWriter, id string) {
	w.Header().Set("X-Limbo-Outcome", "unknown")
	location := h.statusBase + "/v1/operations/" + id
	w.Header().Set("Location", location)
	w.Header().Set("Retry-After", "1")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"operation_id": id, "outcome": "unknown", "status_url": location})
}

func writeError(w http.ResponseWriter, id, code string, status int, retryable bool) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
		"code": code, "message": strings.ReplaceAll(code, "_", " "), "operation_id": id, "retryable": retryable,
	}})
}

func writeResponse(w http.ResponseWriter, response *opstore.Response, outcome string) {
	for key, values := range response.Header {
		if strings.HasPrefix(http.CanonicalHeaderKey(key), "X-Limbo-") {
			continue
		}
		w.Header()[key] = values
	}
	w.Header().Set("X-Limbo-Outcome", outcome)
	w.WriteHeader(response.Status)
	_, _ = w.Write(response.Body)
}
