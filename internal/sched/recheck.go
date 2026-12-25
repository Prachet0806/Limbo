package sched

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/probe"
)

const recheckLease = time.Minute

// recheck repeats the lookup for operations an earlier lookup declared absent,
// in case the effect appeared after that decision.
func (r *Resolver) recheck(ctx context.Context) {
	for ctx.Err() == nil {
		ids, err := r.store.ClaimRechecks(ctx, 16, recheckLease)
		if err != nil && ctx.Err() == nil {
			log.Printf("claim rechecks: %v", err)
		}
		var lookups sync.WaitGroup
		for _, id := range ids {
			lookups.Go(func() {
				if err := r.recheckOne(ctx, id); err != nil && ctx.Err() == nil {
					log.Printf("recheck operation %s: %v", id, err)
				}
			})
		}
		lookups.Wait()
		if len(ids) == 0 {
			wait(ctx, time.Second)
		}
	}
}

func (r *Resolver) recheckOne(ctx context.Context, id string) error {
	operation, err := r.store.Get(ctx, id)
	if err != nil && !errors.Is(err, opstore.ErrNotFound) {
		return err
	}
	if err == nil && operation.State == fsm.Failed && operation.Reason == "not_applied" {
		route := r.routes[operation.Route]
		if route == nil || route.Probe == nil {
			return nil
		}
		result, err := r.lookup(ctx, route, operation)
		if err != nil {
			return err
		}
		switch result {
		case probe.Indeterminate:
			return nil // The claim lapses and the lookup runs again.
		case probe.Found:
			// A client that reopened the operation meanwhile makes this stale.
			_, err := r.store.Change(ctx, operation, fsm.LateEffect, "late_effect", "recheck",
				confirmation(id), opstore.Options{})
			if err != nil && !errors.Is(err, opstore.ErrStale) {
				return err
			}
		}
	}
	return r.store.FinishRecheck(ctx, id)
}
