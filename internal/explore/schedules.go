package explore

import (
	"fmt"
	"math/rand/v2"
)

type Point struct {
	Name  string
	Route string
	Hit   int
}

type Schedule struct {
	Name    string
	Seed    uint64
	Crashes []Point
}

var points = []Point{
	{"after_op_created", "live", 1},
	{"after_inflight_before_send", "live", 1},
	{"after_request_written", "live", 1},
	{"after_response_before_persist", "live", 1},
	{"after_confirmed_before_client_write", "live", 1},
	{"after_unknown_before_enqueue", "probe", 1},
	{"after_probe_enqueued", "probe", 1},
	{"probe_claimed_before_http", "probe", 1},
	{"probe_response_before_persist", "probe", 1},
	{"after_absent_before_replay", "replay", 1},
	{"after_replay_before_persist", "replay", 1},
}

func Schedules(seed uint64, smoke bool) []Schedule {
	if smoke {
		return []Schedule{
			{"smoke/creation", seed, []Point{points[0]}},
			{"smoke/dispatch", seed, []Point{points[5], points[7]}},
			{"smoke/replay", seed, []Point{points[9], points[10]}},
		}
	}
	schedules := make([]Schedule, 0, len(points)*(2+len(points)))
	for _, point := range points {
		schedules = append(schedules, Schedule{fmt.Sprintf("%s@1", point.Name), seed, []Point{point}})
		later := point
		later.Hit = 2
		schedules = append(schedules, Schedule{fmt.Sprintf("%s@2", point.Name), seed, []Point{later}})
		for _, next := range points {
			schedules = append(schedules, Schedule{point.Name + " → " + next.Name, seed, []Point{point, next}})
		}
	}
	rnd := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	rnd.Shuffle(len(schedules), func(i, j int) { schedules[i], schedules[j] = schedules[j], schedules[i] })
	return schedules
}
