package explore

import (
	"bytes"
	"strings"
	"testing"
)

func TestScheduleMatrix(t *testing.T) {
	schedules := Schedules(11, false)
	if len(schedules) != 143 {
		t.Fatalf("got %d schedules", len(schedules))
	}
	names := map[string]bool{}
	singles, pairs := 0, 0
	for i, schedule := range schedules {
		if names[schedule.Name] {
			t.Fatalf("duplicate schedule %q", schedule.Name)
		}
		names[schedule.Name] = true
		if schedule.Name != Schedules(11, false)[i].Name {
			t.Fatal("order changed for a fixed seed")
		}
		switch len(schedule.Crashes) {
		case 1:
			singles++
		case 2:
			pairs++
		}
	}
	if singles != 22 || pairs != 121 {
		t.Fatalf("singles=%d pairs=%d", singles, pairs)
	}
}

func TestReportRejectsUnreachedHookAndMissedMutant(t *testing.T) {
	var out bytes.Buffer
	schedule := Schedules(11, true)[0]
	passed, err := Report(&out, []Result{{Schedule: schedule}}, nil)
	if err != nil || passed || !strings.Contains(out.String(), "0/1") {
		t.Fatalf("unreached hook passed: %t %v\n%s", passed, err, out.String())
	}
	out.Reset()
	passed, err = Report(&out, []Result{{Schedule: schedule, Verified: 1}},
		[]Result{{Mutant: "skip_scheduling", Expected: "O3", Violations: []Violation{{"O1", "different check"}}}})
	if err != nil || passed || !strings.Contains(out.String(), "Mutants caught: 0/1") {
		t.Fatalf("unrelated violation passed: %t %v\n%s", passed, err, out.String())
	}
}
