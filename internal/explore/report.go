package explore

import (
	"fmt"
	"io"
	"strings"
)

func Report(w io.Writer, results, mutants []Result) (bool, error) {
	var report strings.Builder
	report.WriteString("# Limbo crash exploration\n\n")
	report.WriteString("Finite seeded crash schedules supply recovery evidence for the tested fixtures.\n\n")
	report.WriteString("| Seed | Schedule | Verified crashes | Result |\n|---:|---|---:|---|\n")
	failed, verified, requested := 0, 0, 0
	for _, result := range results {
		verified += result.Verified
		requested += len(result.Schedule.Crashes)
		status := describe(result, false)
		if status != "pass" {
			failed++
		}
		fmt.Fprintf(&report, "| %d | %s | %d/%d | %s |\n", result.Schedule.Seed, safe(result.Schedule.Name),
			result.Verified, len(result.Schedule.Crashes), safe(status))
	}
	fmt.Fprintf(&report, "\nClean schedules passed: %d/%d\n\nVerified process exits: %d/%d\n",
		len(results)-failed, len(results), verified, requested)
	caught := 0
	if len(mutants) > 0 {
		report.WriteString("\n| Mutant | Expected check | Result |\n|---|---|---|\n")
		for _, result := range mutants {
			if result.Err == nil && result.Verified == len(result.Schedule.Crashes) &&
				checkPresent(result.Expected, result.Violations) {
				caught++
			}
			fmt.Fprintf(&report, "| %s | %s | %s |\n", result.Mutant, result.Expected, safe(describe(result, true)))
		}
		fmt.Fprintf(&report, "\nMutants caught: %d/%d\n", caught, len(mutants))
	}
	_, err := io.WriteString(w, report.String())
	return len(results) != 0 && failed == 0 && caught == len(mutants), err
}

func describe(result Result, mutant bool) string {
	if result.Err != nil {
		return result.Err.Error()
	}
	if result.Verified != len(result.Schedule.Crashes) {
		return "requested crash did not occur"
	}
	if mutant && !checkPresent(result.Expected, result.Violations) {
		return "expected violation missing"
	}
	if len(result.Violations) == 0 {
		return "pass"
	}
	var messages []string
	for _, violation := range result.Violations {
		messages = append(messages, violation.Check+" "+violation.Detail)
	}
	return strings.Join(messages, "; ")
}

func safe(text string) string {
	return strings.NewReplacer("|", "\\|", "\r", "", "\n", " ").Replace(text)
}
