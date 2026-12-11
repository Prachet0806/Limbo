package explore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

type Violation struct {
	Check  string
	Detail string
}

func (f *fixture) inspect(ctx context.Context, maxWait time.Duration) ([]Violation, error) {
	var all []opstore.Operation
	until := time.Now().Add(maxWait)
	for {
		var err error
		all, err = f.store.List(ctx, "", "", 1000)
		if err != nil {
			return nil, err
		}
		settled := true
		for _, operation := range all {
			settled = settled && operation.State != fsm.Inflight && operation.State != fsm.Unknown
		}
		if settled || time.Now().After(until) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(35 * time.Millisecond):
		}
	}
	f.mu.Lock()
	sends := append([]bankSend(nil), f.sends...)
	f.mu.Unlock()
	violations := []Violation{}
	fail := func(check, format string, args ...any) {
		violations = append(violations, Violation{check, fmt.Sprintf(format, args...)})
	}
	byKey := make(map[string]opstore.Operation, len(all))
	effects := make(map[string]int)
	for route, bank := range f.banks {
		for _, effect := range bank.Effects() {
			effects[route+"/"+effect.ClientRef]++
		}
	}
	for _, operation := range all {
		ref := operation.Route + "/" + operation.Key
		byKey[ref] = operation
		switch operation.State {
		case fsm.Unknown:
			protected, err := f.store.HasDispatch(ctx, operation)
			if err != nil {
				return nil, err
			}
			if !protected {
				fail("O3", "%s is UNKNOWN without due entry or stream delivery", ref)
			} else {
				fail("O3", "%s did not resolve within the fixture deadline", ref)
			}
		case fsm.Inflight:
			fail("O3", "%s remained INFLIGHT after the recovery window", ref)
		case fsm.Confirmed:
			if effects[ref] == 0 {
				fail("O5", "%s is CONFIRMED without an effect", ref)
			}
		case fsm.Failed:
			if operation.Reason == "not_applied" && effects[ref] != 0 {
				fail("O5", "%s is FAILED/not_applied with an effect", ref)
			}
		}
		history, err := f.store.History(ctx, operation.ID)
		if err != nil {
			return nil, err
		}
		if operation.Route == "replay" && operation.Replays > 0 && effects[ref] > 0 && operation.State != fsm.Confirmed {
			steps := make([]string, 0, len(history))
			for _, entry := range history {
				when, _ := strconv.ParseInt(fmt.Sprint(entry["ts_ms"]), 10, 64)
				steps = append(steps, fmt.Sprintf("%s/%s@%+dms", entry["to"], entry["reason"], when-operation.UnknownMS))
			}
			fail("O5", "%s ended in %s (%s) after an applied replay; deadline +%dms from first UNKNOWN; history %s",
				ref, operation.State, operation.Reason, operation.DeadlineMS-operation.UnknownMS, strings.Join(steps, " → "))
		}
		for i, entry := range history {
			version, _ := strconv.Atoi(fmt.Sprint(entry["version"]))
			if version != i+1 {
				fail("I7", "%s expected version %d, saw %d", ref, i+1, version)
			}
			if i != 0 {
				prior := history[i-1]
				attempt, _ := strconv.Atoi(fmt.Sprint(entry["attempt"]))
				expected, _ := strconv.Atoi(fmt.Sprint(prior["attempt"]))
				if entry["to"] == string(fsm.Inflight) {
					expected++
				}
				if entry["from"] != prior["to"] || attempt != expected {
					fail("I3", "%s has discontinuous state or attempt history", ref)
				}
			}
			if entry["reason"] == "lease_expired" && entry["to"] != string(fsm.Unknown) {
				fail("I5", "%s did not recover an expired lease as UNKNOWN", ref)
			}
		}
		if len(history) != operation.Version {
			fail("I7", "%s state version %d disagrees with %d events", ref, operation.Version, len(history))
		}
	}
	for ref, id := range f.seen {
		if operation, ok := byKey[ref]; !ok || id == "" || operation.ID != id {
			fail("O1", "%s was acknowledged with %q but no matching operation remains", ref, id)
		}
	}
	for ref, count := range effects {
		if _, ok := byKey[ref]; !ok {
			fail("O1", "%s has an effect without a durable operation", ref)
		}
		if count > 1 {
			fail("O2", "%s produced %d effects", ref, count)
		}
	}
	sendsByKey := map[string]int{}
	for _, send := range sends {
		ref := send.route + "/" + send.key
		sendsByKey[ref]++
		if !send.durable {
			fail("O1", "%s reached the bank without durable INFLIGHT", ref)
		}
		if sendsByKey[ref] > 1 && (send.attempt < 2 || send.reason != "replay_reserved" ||
			send.route != "replay" || sendsByKey[ref] > 2) {
			fail("I1", "%s sent a request outside the permitted replay reservation", ref)
		}
	}
	ledger, err := f.store.Ledger(ctx, time.Hour)
	if err != nil {
		return nil, err
	}
	opsByRoute := map[string]int64{}
	for _, op := range all {
		opsByRoute[op.Route]++
	}
	for route, stats := range ledger {
		accounted := stats["non_terminal"] + stats["unresolved"]
		for field, count := range stats {
			if strings.HasPrefix(field, "confirmed_") || strings.HasPrefix(field, "failed_") {
				accounted += count
			}
		}
		if stats["created"] != accounted || stats["created"] != opsByRoute[route] {
			fail("O4", "%s has ledger %v for %d operations", route, stats, opsByRoute[route])
		}
		delete(opsByRoute, route)
	}
	for route, count := range opsByRoute {
		fail("O4", "%s has %d operations and no ledger", route, count)
	}
	return violations, nil
}

func checkPresent(check string, violations []Violation) bool {
	for _, violation := range violations {
		if violation.Check == check {
			return true
		}
	}
	return false
}

var errNoMutantViolation = errors.New("expected oracle violation missing")
