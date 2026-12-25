package fsm

type State string

const (
	Inflight   State = "INFLIGHT"
	Unknown    State = "UNKNOWN"
	Confirmed  State = "CONFIRMED"
	Failed     State = "FAILED"
	Unresolved State = "UNRESOLVED"
)

type Event string

const (
	Success       Event = "success"
	Rejection     Event = "definitive_reject"
	NotApplied    Event = "not_applied"
	Ambiguous     Event = "ambiguous"
	Reopen        Event = "reopen"
	Resolve       Event = "resolve"
	Continue      Event = "continue"
	Exhaust       Event = "exhaust"
	Replay        Event = "replay"
	ManualConfirm Event = "manual_confirm"
	ManualFail    Event = "manual_fail"
	LateEffect    Event = "late_effect"
)

func Next(state State, event Event) (State, bool) {
	if state == Unknown || state == Unresolved {
		switch event {
		case ManualConfirm:
			return Confirmed, true
		case ManualFail:
			return Failed, true
		}
	}
	if state == Failed && event == Reopen {
		return Inflight, true
	}
	if state == Failed && event == LateEffect {
		return Confirmed, true
	}
	if state == Unknown {
		switch event {
		case Resolve:
			return Confirmed, true
		case NotApplied, Rejection:
			return Failed, true
		case Continue:
			return Unknown, true
		case Exhaust:
			return Unresolved, true
		case Replay:
			return Inflight, true
		}
	}
	if state != Inflight {
		return "", false
	}
	switch event {
	case Success:
		return Confirmed, true
	case Rejection, NotApplied:
		return Failed, true
	case Ambiguous:
		return Unknown, true
	default:
		return "", false
	}
}
