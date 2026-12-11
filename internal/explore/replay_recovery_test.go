package explore

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

func TestReplayConfirmsAfterDelayedRestart(t *testing.T) {
	proxy, addr := os.Getenv("LIMBO_EXPLORE_PROXY"), os.Getenv("LIMBO_REDIS_TEST")
	if proxy == "" || addr == "" {
		t.Skip("set LIMBO_EXPLORE_PROXY to a failpoints build and LIMBO_REDIS_TEST to Redis")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	settings := Settings{Proxy: proxy, Redis: addr}
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	t.Cleanup(func() { _ = db.Close() })
	prefix := "limbo-explore:" + opstore.NewID() + ":"
	t.Cleanup(func() {
		if err := cleanup(db, prefix); err != nil {
			t.Error(err)
		}
	})
	store := opstore.New(db, prefix)
	f, err := newFixture(store, t.TempDir(), 22)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.server.Close)

	start := func(point Point) *child {
		t.Helper()
		ch, err := launch(ctx, settings, f.policy, prefix, point, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ch.stop)
		return ch
	}
	wantCrash := func(ch *child, point Point) {
		t.Helper()
		select {
		case <-ch.done:
			if err := ch.crashed(point); err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v: %s", point.Name, ctx.Err(), ch.log.String())
		}
	}
	const key = "seed-22-stage-1-op-1"
	beforeReplay := Point{"after_absent_before_replay", "replay", 1}
	first := start(beforeReplay)
	if status, err := f.request(ctx, first, "replay", key); err != nil || status != http.StatusAccepted {
		t.Fatalf("initial request status=%d err=%v", status, err)
	}
	wantCrash(first, beforeReplay)
	afterReplay := Point{"after_replay_before_persist", "replay", 1}
	wantCrash(start(afterReplay), afterReplay)

	op, err := store.GetByKey(ctx, "replay", key)
	if err != nil || op.State != fsm.Inflight || op.Attempt != 2 || len(f.banks["replay"].Effects()) != 1 {
		t.Fatalf("expected a durable replay reservation and one bank effect before restart: %+v err=%v", op, err)
	}
	now, err := store.Time(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Hold recovery until the old three-second fixture budget would have elapsed.
	restartAt := time.UnixMilli(op.UnknownMS).Add(3*time.Second + 100*time.Millisecond)
	timer := time.NewTimer(restartAt.Sub(now))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	start(Point{})
	violations, err := f.inspect(ctx, 3*time.Second)
	if err != nil || len(violations) != 0 {
		t.Fatalf("replay after delayed restart: %v, %v", violations, err)
	}
}
