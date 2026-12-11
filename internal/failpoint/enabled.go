//go:build failpoints

package failpoint

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
)

const Enabled = true

var target, hitNumber = readTarget()
var hits atomic.Int64
var mutant = os.Getenv("LIMBO_MUTANT")

func readTarget() (string, int64) {
	raw := os.Getenv("LIMBO_FAILPOINT")
	if raw == "" {
		return "", 0
	}
	fields := strings.Split(raw, ":")
	if len(fields) == 3 && fields[0] != "" && fields[1] == "exit" {
		if hit, err := strconv.ParseInt(fields[2], 10, 64); err == nil && hit > 0 {
			return fields[0], hit
		}
	}
	fmt.Fprintln(os.Stderr, "invalid LIMBO_FAILPOINT: expected name:exit:positive_hit_number")
	os.Exit(2)
	return "", 0
}

func Hit(name string) {
	if name == target && hits.Add(1) == hitNumber {
		fmt.Fprintf(os.Stderr, "limbo_failpoint %s %d\n", name, hitNumber)
		os.Exit(137)
	}
}

func Mutant(name string) bool { return mutant == name }
