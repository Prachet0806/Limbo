package integration

import (
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/sched"
)

func TestOperationIndexesBackfillAndExpire(t *testing.T) {
	store, db, prefix := redisStore(t)
	ctx := t.Context()
	index := prefix + "operations"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now, err := store.Time(ctx)
	must(err)
	legacy := prefix + "op:legacy"
	must(db.HSet(ctx, legacy, "id", "legacy", "route", "charge", "state", string(fsm.Confirmed),
		"created_ms", now.Add(-time.Second).UnixMilli()).Err())
	must(db.ZAdd(ctx, index, redis.Z{Score: float64(now.Add(-time.Second).UnixMilli()), Member: "legacy"},
		redis.Z{Score: 1, Member: "already-expired"}).Err())
	must(db.PExpire(ctx, legacy, time.Minute).Err())
	current, _, err := store.Begin(ctx, opstore.NewID(), "charge", "current", "hash", time.Minute, opstore.BodyInput{})
	must(err)
	must(store.Apply(ctx, current, fsm.Success, "success", "live", &opstore.Response{Status: 201, Body: []byte("result")}))
	first, err := store.List(ctx, fsm.Confirmed, "charge", 10)
	must(err)
	if len(first) != 2 || first[0].ID != current.ID || first[1].ID != "legacy" {
		t.Fatalf("list during upgrade: %+v", first)
	}
	_, _, err = store.Sweep(ctx, "0")
	must(err)
	marker, err := db.Get(ctx, index+":indexed").Result()
	must(err)
	if marker != "done" || db.ZCard(ctx, index).Val() != 2 || db.ZCard(ctx, index+":expiry").Val() != 2 {
		t.Fatal("sweep failed to migrate the existing index")
	}
	list, err := store.List(ctx, fsm.Confirmed, "charge", 10)
	must(err)
	if len(list) != 2 || list[0].ID != current.ID || list[1].ID != "legacy" || list[0].ResponseRaw != "" {
		t.Fatalf("indexed list: %+v", list)
	}
	inflight, err := store.List(ctx, fsm.Inflight, "", 10)
	must(err)
	if len(inflight) != 0 {
		t.Fatalf("confirmed operation remains in the inflight index: %+v", inflight)
	}

	must(db.PExpire(ctx, legacy, time.Millisecond).Err())
	must(db.ZAdd(ctx, index+":expiry", redis.Z{Score: 1, Member: "charge:legacy"}).Err())
	for deadline := time.Now().Add(time.Second); db.Exists(ctx, legacy).Val() != 0; {
		if time.Now().After(deadline) {
			t.Fatal("legacy operation did not expire")
		}
		time.Sleep(time.Millisecond)
	}
	_, _, err = store.Sweep(ctx, "0")
	must(err)
	for _, key := range []string{index, index + ":state:CONFIRMED", index + ":route:charge", index + ":route:charge:CONFIRMED", index + ":expiry"} {
		if count, err := db.ZCard(ctx, key).Result(); err != nil || count != 1 {
			t.Fatalf("%s count = %d, error = %v", key, count, err)
		}
	}

	retry, _, err := store.Begin(ctx, opstore.NewID(), "charge", "retry", "hash", time.Minute, opstore.BodyInput{})
	must(err)
	must(store.Apply(ctx, retry, fsm.NotApplied, "not_applied", "live", nil))
	retry, err = store.Get(ctx, retry.ID)
	must(err)
	_, err = store.Reopen(ctx, retry, time.Minute, opstore.BodyInput{})
	must(err)
	if ttl := db.PTTL(ctx, prefix+"op:"+retry.ID).Val(); ttl != -1 {
		t.Fatalf("reopened operation still has a TTL: %v", ttl)
	}
	if err := db.ZScore(ctx, index+":expiry", "charge:"+retry.ID).Err(); err != redis.Nil {
		t.Fatalf("reopened operation still has an expiry entry: %v", err)
	}
}

func TestUnresolvedIsKeptUntilDecided(t *testing.T) {
	for _, decision := range []fsm.Event{fsm.ManualConfirm, fsm.ManualFail} {
		t.Run(string(decision), func(t *testing.T) {
			store, db, prefix := redisStore(t)
			ctx := t.Context()
			op := beginUnknown(t, store, "undecided")
			op, err := store.Change(ctx, op, fsm.Exhaust, "resolution_exhausted", "", nil, opstore.Options{})
			if err != nil {
				t.Fatal(err)
			}
			key := prefix + "op:" + op.ID
			keys := []string{key, key + ":history", db.HGet(ctx, key, "binding").Val()}
			for _, key := range keys {
				if ttl := db.PTTL(ctx, key).Val(); ttl != -1 {
					t.Errorf("unresolved %s has TTL %v", key, ttl)
				}
			}
			expiry := prefix + "operations:expiry"
			if count := db.ZCard(ctx, expiry).Val(); count != 0 {
				t.Errorf("unresolved operation has %d expiry entries", count)
			}
			if _, err := store.Change(ctx, op, decision, "manual_decision", "manual", nil, opstore.Options{}); err != nil {
				t.Fatal(err)
			}
			for _, key := range keys {
				if ttl := db.PTTL(ctx, key).Val(); ttl < 6*24*time.Hour || ttl > 7*24*time.Hour {
					t.Errorf("decided %s has TTL %v", key, ttl)
				}
			}
			if count := db.ZCard(ctx, expiry).Val(); count != 1 {
				t.Errorf("decided operation has %d expiry entries", count)
			}
		})
	}
}

func TestSweeperKeepsOlderUnresolved(t *testing.T) {
	store, db, prefix := redisStore(t)
	ctx := t.Context()
	unresolved, err := store.Change(ctx, beginUnknown(t, store, "older"), fsm.Exhaust, "resolution_exhausted", "", nil, opstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := store.Change(ctx, beginUnknown(t, store, "decided"), fsm.ManualConfirm, "manual_decision", "manual", nil, opstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the expiry that older versions set.
	key := prefix + "op:" + unresolved.ID
	keys := []string{key, key + ":history", db.HGet(ctx, key, "binding").Val()}
	for _, key := range keys {
		if !db.PExpire(ctx, key, time.Hour).Val() {
			t.Fatalf("%s does not exist", key)
		}
	}
	db.ZAdd(ctx, prefix+"operations:expiry", redis.Z{Score: 1, Member: "charge:" + unresolved.ID})
	startResolver(t, sched.New(store, nil, nil))
	for _, key := range keys {
		for deadline := time.Now().Add(5 * time.Second); db.PTTL(ctx, key).Val() != -1; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s still expires", key)
			}
		}
	}
	if members := db.ZRange(ctx, prefix+"operations:expiry", 0, -1).Val(); len(members) != 1 || members[0] != "charge:"+confirmed.ID {
		t.Fatalf("expiry entries: %v", members)
	}
	if ttl := db.PTTL(ctx, prefix+"op:"+confirmed.ID).Val(); ttl <= 0 {
		t.Fatalf("confirmed operation lost its expiry: %v", ttl)
	}
	var metrics strings.Builder
	if err := store.WriteMetrics(ctx, &metrics, []string{"idle"}); err != nil {
		t.Fatal(err)
	}
	// "charge" is not in the policy here, but its operation still needs a decision.
	for _, line := range []string{`limbo_unresolved_current{route="charge"} 1`, `limbo_unresolved_current{route="idle"} 0`} {
		if !strings.Contains(metrics.String(), line) {
			t.Errorf("metrics lack %s", line)
		}
	}
}

func TestMalformedProbeDeliveryDoesNotBlockReclaim(t *testing.T) {
	store, db, prefix := redisStore(t)
	ctx := t.Context()
	stream := prefix + "probe"
	if err := store.EnsureGroup(ctx); err != nil {
		t.Fatal(err)
	}
	bad, err := db.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"id": "malformed"}}).Result()
	if err != nil {
		t.Fatal(err)
	}
	good, err := db.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"id": "recoverable", "version": 1}}).Result()
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "probers", Consumer: "stopped", Streams: []string{stream, ">"}, Count: 2,
	}).Result()
	if err != nil {
		t.Fatal(err)
	}
	next, jobs, err := store.Reclaim(ctx, "replacement", "0-0", 0)
	if err != nil || next != "0-0" || len(jobs) != 1 || jobs[0].ID != good {
		t.Fatalf("reclaim next=%s jobs=%+v err=%v", next, jobs, err)
	}
	if messages := db.XRange(ctx, stream, bad, bad).Val(); len(messages) != 0 {
		t.Fatalf("malformed delivery still in stream: %v", messages)
	}
	if err := store.Ack(ctx, jobs[0]); err != nil {
		t.Fatal(err)
	}
	pending, err := db.XPending(ctx, stream, "probers").Result()
	if err != nil || pending.Count != 0 {
		t.Fatalf("pending=%v err=%v", pending, err)
	}
}

func TestSweeperTrimsExistingDeadLetters(t *testing.T) {
	store, db, prefix := redisStore(t)
	ctx := t.Context()
	dlq := prefix + "dlq"
	_, err := db.Eval(ctx, `for i = 1, 10250 do redis.call('XADD', KEYS[1], '*', 'id', i) end return 1`, []string{dlq}).Result()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Sweep(ctx, "0"); err != nil {
		t.Fatal(err)
	}
	if count := db.XLen(ctx, dlq).Val(); count < 10000 || count >= 10250 {
		t.Fatalf("approximate trim retained %d dead letters", count)
	}
}
