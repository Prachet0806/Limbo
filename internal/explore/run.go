package explore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/opstore"
)

const (
	scheduleTimeout       = 17 * time.Second
	replayFixtureDeadline = 6 * time.Second
	recoveryObservation   = replayFixtureDeadline + time.Second
)

type Settings struct {
	Proxy   string
	Redis   string
	Workers int
	Smoke   bool
	Mutants bool
}

type Result struct {
	Schedule   Schedule
	Verified   int
	Violations []Violation
	Err        error
	Mutant     string
	Expected   string
}

type mutantCase struct {
	name   string
	point  Point
	expect string
}

var mutants = []mutantCase{
	{"timeout_is_failure", Point{}, "O2"},
	{"persist_after_send", Point{"after_response_before_persist", "live", 1}, "O1"},
	{"recover_as_failed", Point{"after_response_before_persist", "ambiguous", 1}, "O5"},
	{"skip_scheduling", Point{}, "O3"},
}

func Run(ctx context.Context, settings Settings, seeds []uint64) ([]Result, []Result, error) {
	db := redis.NewClient(&redis.Options{Addr: settings.Redis, MaxRetries: -1})
	defer db.Close()
	if err := db.Ping(ctx).Err(); err != nil {
		return nil, nil, err
	}
	aof, err := db.ConfigGet(ctx, "append*").Result()
	if err != nil {
		return nil, nil, err
	}
	if aof["appendonly"] != "yes" || aof["appendfsync"] != "always" {
		return nil, nil, errors.New("use a dedicated Redis instance with appendonly yes and appendfsync always")
	}
	var schedules []Schedule
	for _, seed := range seeds {
		schedules = append(schedules, Schedules(seed, settings.Smoke)...)
	}
	results := make([]Result, len(schedules))
	var workers sync.WaitGroup
	work := make(chan int)
	for range min(len(schedules), settings.Workers) {
		workers.Go(func() {
			for index := range work {
				results[index] = runOne(ctx, settings, db, schedules[index], mutantCase{})
			}
		})
	}
	for index := range schedules {
		work <- index
	}
	close(work)
	workers.Wait()
	var mutations []Result
	if settings.Mutants {
		for _, mutant := range mutants {
			schedule := Schedule{Name: mutant.name, Seed: seeds[0]}
			if mutant.point.Name != "" {
				schedule.Crashes = []Point{mutant.point}
			}
			mutations = append(mutations, runOne(ctx, settings, db, schedule, mutant))
		}
	}
	return results, mutations, nil
}

func runOne(parent context.Context, settings Settings, db *redis.Client, schedule Schedule, mutant mutantCase) (result Result) {
	result.Schedule, result.Mutant, result.Expected = schedule, mutant.name, mutant.expect
	ctx, cancel := context.WithTimeout(parent, scheduleTimeout)
	defer cancel()
	prefix := "limbo-explore:" + opstore.NewID() + ":"
	defer func() {
		if err := cleanup(db, prefix); err != nil {
			result.Err = errors.Join(result.Err, fmt.Errorf("clear schedule namespace: %w", err))
		}
	}()
	dir, err := os.MkdirTemp("", "limbo-explore-")
	if err != nil {
		result.Err = err
		return
	}
	defer os.RemoveAll(dir)
	f, err := newFixture(opstore.New(db, prefix), dir, schedule.Seed)
	if err != nil {
		result.Err = err
		return
	}
	defer f.server.Close()
	for i, point := range schedule.Crashes {
		process, err := launch(ctx, settings, f.policy, prefix, point, mutant.name)
		if err != nil {
			result.Err = err
			return
		}
		err = f.drive(ctx, process, point, i+1, schedule.Seed)
		process.stop()
		if err != nil {
			result.Err = err
			return
		}
		result.Verified++
	}
	recoveryMutant := mutant.name
	if recoveryMutant == "persist_after_send" {
		recoveryMutant = ""
	}
	process, err := launch(ctx, settings, f.policy, prefix, Point{}, recoveryMutant)
	if err != nil {
		result.Err = err
		return
	}
	defer process.stop()
	switch mutant.name {
	case "timeout_is_failure":
		for range 2 {
			status, err := f.request(ctx, process, "probe", "mutant-timeout")
			if err != nil || status != http.StatusServiceUnavailable {
				result.Err = fmt.Errorf("timeout mutant did not return retryable failure: status %d, %v", status, err)
				return
			}
		}
	case "skip_scheduling":
		status, err := f.request(ctx, process, "probe", "mutant-unscheduled")
		if err != nil || status != http.StatusAccepted {
			result.Err = fmt.Errorf("schedule mutant did not create an unknown: status %d, %v", status, err)
			return
		}
	}
	maxWait := recoveryObservation
	if mutant.name == "skip_scheduling" {
		maxWait = 500 * time.Millisecond
	}
	result.Violations, result.Err = f.inspect(ctx, maxWait)
	if result.Err == nil && mutant.expect != "" && !checkPresent(mutant.expect, result.Violations) {
		result.Err = errNoMutantViolation
	}
	return
}

func cleanup(db *redis.Client, prefix string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var keys []string
	iter := db.Scan(ctx, 0, prefix+"*", 200).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := iter.Err(); err != nil {
		return err
	}
	if len(keys) != 0 {
		return db.Del(ctx, keys...).Err()
	}
	return nil
}
