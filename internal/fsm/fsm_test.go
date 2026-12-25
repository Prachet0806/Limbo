package fsm

import "testing"

// TestNext checks every state and event pair against the README state diagram.
func TestNext(t *testing.T) {
	allowed := map[State]map[Event]State{
		Inflight: {Success: Confirmed, Rejection: Failed, NotApplied: Failed, Ambiguous: Unknown},
		Unknown: {
			Resolve: Confirmed, NotApplied: Failed, Rejection: Failed, Continue: Unknown,
			Exhaust: Unresolved, Replay: Inflight, ManualConfirm: Confirmed, ManualFail: Failed,
		},
		Unresolved: {ManualConfirm: Confirmed, ManualFail: Failed},
		Failed:     {Reopen: Inflight, LateEffect: Confirmed},
		Confirmed:  {},
	}
	events := []Event{Success, Rejection, NotApplied, Ambiguous, Reopen, Resolve, Continue, Exhaust, Replay, ManualConfirm, ManualFail, LateEffect}
	for state, transitions := range allowed {
		for _, event := range events {
			want, wantOK := transitions[event]
			got, ok := Next(state, event)
			if got != want || ok != wantOK {
				t.Errorf("Next(%s, %s) = %q, %v; want %q, %v", state, event, got, ok, want, wantOK)
			}
		}
	}
	if got, ok := Next("NEW", Success); ok || got != "" {
		t.Errorf("unknown state accepted: %q", got)
	}
}
