package sched

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"limbo/internal/config"
	"limbo/internal/failpoint"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/probe"
	"limbo/internal/proxy"
)

// replayBackoff spaces repeated keyed replays, so a short outage does not use them all.
var replayBackoff = config.Backoff{Initial: 200 * time.Millisecond, Max: 30 * time.Second, Factor: 2, Jitter: 0.2}

func (r *Resolver) replay(ctx context.Context, route *config.Route, operation opstore.Operation, progress opstore.Progress, provenAbsent bool) error {
	skip := func() error {
		progress.Strategy = operation.Strategy + 1
		return r.reschedule(ctx, operation, progress, route.ResolutionDelay(progress.Strategy))
	}
	kind := "key"
	if !route.Idempotency.UpstreamHonorsKey || operation.Key == "" {
		if !provenAbsent || !route.Resolve.UnsafeReplay {
			return skip()
		}
		kind = "unsafe"
	}
	if operation.Replays >= route.Resolve.MaxReplays || !route.Body.Store {
		return skip()
	}
	body, err := r.store.ReplayBody(ctx, r.cipher, operation.ID)
	if errors.Is(err, opstore.ErrBodyUnavailable) {
		return skip()
	}
	if err != nil {
		return err
	}
	request := &http.Request{
		Method: route.Match.Method, URL: &url.URL{Path: body.Path, RawPath: body.RawPath, RawQuery: body.RawQuery},
		Header: make(http.Header),
	}
	for name, values := range body.Headers {
		request.Header[name] = values
	}
	if !probe.Authorize(request, route) {
		return skip()
	}
	if operation.Key != "" {
		request.Header.Set(route.Idempotency.Header, operation.Key)
	}
	if body.ContentType != "" {
		request.Header.Set("Content-Type", body.ContentType)
	}
	if provenAbsent {
		failpoint.Hit("after_absent_before_replay")
		progress.Absences = 0
	}
	reserved, err := r.store.Change(ctx, operation, fsm.Replay, "replay_reserved", "", nil, opstore.Options{
		LeaseMS: (route.Upstream.Timeout + time.Second).Milliseconds(), ReplayKind: kind, Progress: &progress,
	})
	if errors.Is(err, opstore.ErrDeadline) {
		return r.terminal(ctx, operation, fsm.Exhaust, "resolution_exhausted", "", nil)
	}
	if err != nil {
		return err
	}
	r.store.Metrics().Increment("limbo_replay_total", "route", route.Name, "kind", kind)
	response, callErr := proxy.Forward(ctx, route, r.clients[route.Name], request, body.Body)
	failpoint.Hit("after_replay_before_persist")
	event, reason, _ := proxy.Classify(route, response, callErr)
	if event == fsm.NotApplied {
		// A replay that was never sent cannot establish what the original attempt did.
		event, reason = fsm.Ambiguous, "replay_not_sent"
	}
	if event == fsm.Ambiguous {
		response = nil
	}
	by := "key_replay"
	if kind == "unsafe" {
		by = "unsafe_replay"
	}
	delay := route.ResolutionDelay(progress.Strategy)
	if !provenAbsent && progress.Strategy == operation.Strategy {
		delay = backoff(replayBackoff, operation.Replays+1)
	}
	result, err := r.store.Change(ctx, reserved, event, reason, by, response,
		opstore.Options{DelayMS: delay.Milliseconds()})
	if err != nil || event != fsm.Ambiguous {
		return err
	}
	return r.store.Schedule(ctx, result)
}
