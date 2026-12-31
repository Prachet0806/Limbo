package sched

import (
	"context"
	"errors"
	"log"
	"time"

	"limbo/internal/failpoint"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

// unknownRouteGrace lets a sidecar that knows the route recover a lease first, with its own deadline and settle delay.
const unknownRouteGrace = time.Minute

func (r *Resolver) sweep(ctx context.Context) {
	cursor := "0"
	var kept time.Time
	for ctx.Err() == nil {
		// Repeat, because older sidecars still set an expiry during a rollout.
		if time.Since(kept) >= time.Minute {
			kept = time.Now()
			if err := r.store.KeepUnresolved(ctx); err != nil && ctx.Err() == nil {
				log.Printf("keep unresolved operations: %v", err)
			}
		}
		next, expired, err := r.store.Sweep(ctx, cursor)
		if err == nil {
			cursor = next
			for _, id := range expired {
				err := r.recover(ctx, id)
				if err != nil && !errors.Is(err, opstore.ErrStale) && ctx.Err() == nil {
					log.Printf("recover lease for %s: %v", id, err)
				}
			}
		} else if ctx.Err() == nil {
			log.Printf("sweep operations: %v", err)
		}
		wait(ctx, 40*time.Millisecond)
	}
}

func (r *Resolver) recover(ctx context.Context, id string) error {
	operation, err := r.store.Get(ctx, id)
	if errors.Is(err, opstore.ErrNotFound) || err == nil && operation.State != fsm.Inflight {
		return nil
	}
	if err != nil {
		return err
	}
	options := opstore.Options{ExpiredLease: true, MaxAgeMS: (15 * time.Minute).Milliseconds()}
	if route := r.routes[operation.Route]; route != nil {
		options.MaxAgeMS = route.Resolve.MaxUnknownAge.Milliseconds()
		options.DelayMS = route.ResolutionDelay(operation.Strategy).Milliseconds()
	} else {
		now, err := r.store.Time(ctx)
		if err != nil || now.Sub(time.UnixMilli(operation.LeaseMS)) < unknownRouteGrace {
			return err
		}
	}
	if failpoint.Mutant("recover_as_failed") {
		_, err := r.store.Change(ctx, operation, fsm.NotApplied, "not_applied", "recovery", nil, options)
		return err
	}
	updated, err := r.store.Change(ctx, operation, fsm.Ambiguous, "lease_expired", "", nil, options)
	if err != nil {
		return err
	}
	return r.store.Schedule(ctx, updated)
}

func (r *Resolver) reclaim(ctx context.Context, consumer string) {
	minIdle := 200 * time.Millisecond
	for _, route := range r.routes {
		minIdle = max(minIdle, route.Upstream.Timeout+100*time.Millisecond)
	}
	cursor := "0-0"
	for ctx.Err() == nil {
		next, jobs, err := r.store.Reclaim(ctx, consumer, cursor, minIdle)
		if err != nil && ctx.Err() == nil {
			log.Printf("reclaim probe jobs: %v", err)
		}
		cursor = next
		for _, job := range jobs {
			r.process(ctx, job)
		}
		wait(ctx, 80*time.Millisecond)
	}
}
