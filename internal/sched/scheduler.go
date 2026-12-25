package sched

import (
	"context"
	"crypto/cipher"
	"log"
	"net/http"
	"sync"
	"time"

	"limbo/internal/config"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
)

// ProbeWorkers is the number of concurrent probe and replay workers per process.
const ProbeWorkers = 32

type Resolver struct {
	store   *opstore.Store
	routes  map[string]*config.Route
	clients map[string]*http.Client
	cipher  cipher.AEAD
}

func New(store *opstore.Store, routes []config.Route, aead cipher.AEAD) *Resolver {
	resolver := &Resolver{
		store: store, routes: make(map[string]*config.Route, len(routes)),
		clients: make(map[string]*http.Client, len(routes)), cipher: aead,
	}
	for i := range routes {
		route := &routes[i]
		resolver.routes[route.Name] = route
		resolver.clients[route.Name] = proxy.RouteClient(route)
	}
	return resolver
}

func (r *Resolver) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := r.store.EnsureGroup(ctx); err == nil {
			break
		}
		wait(ctx, 200*time.Millisecond)
	}
	var workers sync.WaitGroup
	workers.Go(func() { r.work(ctx, opstore.NewID()) })
	var webhooks, rechecks bool
	for _, route := range r.routes {
		webhooks = webhooks || route.Webhook != nil
		rechecks = rechecks || route.Probe != nil && route.Probe.RecheckAfter > 0
	}
	if webhooks {
		workers.Go(func() { r.notify(ctx, opstore.NewID()) })
	}
	if rechecks {
		workers.Go(func() { r.recheck(ctx) })
	}
	workers.Go(func() { r.sweep(ctx) })
	workers.Go(func() { r.reclaim(ctx, opstore.NewID()) })
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := r.store.MoveDue(ctx); err != nil && ctx.Err() == nil {
			log.Printf("move due: %v", err)
			wait(ctx, 200*time.Millisecond)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	workers.Wait()
	for _, client := range r.clients {
		client.CloseIdleConnections()
	}
}

func wait(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
