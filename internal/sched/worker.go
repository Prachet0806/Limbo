package sched

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"time"

	"limbo/internal/config"
	"limbo/internal/failpoint"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/probe"
)

func (r *Resolver) work(ctx context.Context, consumer string) {
	for ctx.Err() == nil {
		job, err := r.store.ReadJob(ctx, consumer)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("read probe job: %v", err)
				wait(ctx, 200*time.Millisecond)
			}
			continue
		}
		if job == nil {
			continue
		}
		r.process(ctx, *job)
	}
}

func (r *Resolver) process(ctx context.Context, job opstore.Job) {
	if err := r.handle(ctx, job); err != nil && !errors.Is(err, opstore.ErrStale) {
		if ctx.Err() == nil {
			log.Printf("resolve operation %s: %v", job.OpID, err)
		}
		return
	}
	if err := r.store.Ack(ctx, job); err != nil && ctx.Err() == nil {
		log.Printf("ack probe job: %v", err)
	}
}

func (r *Resolver) handle(ctx context.Context, job opstore.Job) error {
	operation, err := r.store.Get(ctx, job.OpID)
	if errors.Is(err, opstore.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if operation.State != fsm.Unknown || operation.Version != job.Version || operation.JobID != job.ID {
		return nil
	}
	route := r.routes[operation.Route]
	now, err := r.store.Time(ctx)
	if err != nil {
		return err
	}
	if route == nil || operation.DeadlineMS <= now.UnixMilli() || operation.Strategy >= len(route.Resolve.Strategies) {
		return r.terminal(ctx, operation, fsm.Exhaust, "resolution_exhausted", "", nil)
	}
	progress := opstore.Progress{Strategy: operation.Strategy, Probes: operation.Probes, Absences: operation.Absences}
	switch route.Resolve.Strategies[operation.Strategy] {
	case "key_replay":
		progress.Strategy++
		return r.replay(ctx, route, operation, progress, false)
	case "probe":
		return r.check(ctx, route, operation, progress)
	default:
		return r.reschedule(ctx, operation, progress, time.Duration(operation.DeadlineMS-now.UnixMilli())*time.Millisecond)
	}
}

func (r *Resolver) check(ctx context.Context, route *config.Route, operation opstore.Operation, progress opstore.Progress) error {
	var body []byte
	if route.Body.Store {
		replay, err := r.store.ReplayBody(ctx, r.cipher, operation.ID)
		if err != nil && !errors.Is(err, opstore.ErrBodyUnavailable) {
			return err
		}
		body = replay.Body
	}
	failpoint.Hit("probe_claimed_before_http")
	result := probe.Run(ctx, route, r.clients[route.Name], operation, body)
	label := string(result)
	if result == probe.Indeterminate {
		label = "error"
	}
	r.store.Metrics().Increment("limbo_probe_total", "route", route.Name, "result", label)
	failpoint.Hit("probe_response_before_persist")
	progress.Probes++
	if result == probe.Found {
		return r.terminal(ctx, operation, fsm.Resolve, "effect_found", "probe", confirmation(operation.ID))
	}
	if result == probe.Absent {
		progress.Absences++
		if progress.Absences >= route.Probe.AbsentConfirmations {
			if route.Resolve.OnAbsent == "fail" {
				return r.terminal(ctx, operation, fsm.NotApplied, "not_applied", "probe", nil)
			}
			return r.replay(ctx, route, operation, progress, true)
		}
	} else {
		progress.Absences = 0
	}
	if progress.Probes >= route.Probe.Attempts {
		return r.terminal(ctx, operation, fsm.Exhaust, "probe_attempts_exhausted", "", nil)
	}
	return r.reschedule(ctx, operation, progress, backoff(route.Probe.Backoff, progress.Probes))
}

func (r *Resolver) terminal(ctx context.Context, operation opstore.Operation, event fsm.Event, reason, by string, response *opstore.Response) error {
	_, err := r.store.Change(ctx, operation, event, reason, by, response, opstore.Options{})
	return err
}

func (r *Resolver) reschedule(ctx context.Context, operation opstore.Operation, progress opstore.Progress, delay time.Duration) error {
	updated, err := r.store.Change(ctx, operation, fsm.Continue, "resolution_pending", "", nil, opstore.Options{
		Progress: &progress, DelayMS: delay.Milliseconds(),
	})
	if err != nil {
		return err
	}
	return r.store.Schedule(ctx, updated)
}

func backoff(config config.Backoff, attempt int) time.Duration {
	exponential := float64(config.Initial) * math.Pow(config.Factor, float64(attempt-1))
	delay := min(exponential, float64(config.Max))
	delay *= 1 + config.Jitter*(2*rand.Float64()-1)
	return time.Duration(max(float64(time.Millisecond), min(delay, float64(config.Max))))
}

func confirmation(id string) *opstore.Response {
	body, _ := json.Marshal(map[string]string{"operation_id": id, "outcome": "confirmed"})
	return &opstore.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}
}
