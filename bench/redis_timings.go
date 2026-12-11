package main

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

type redisTimings struct {
	mu         sync.Mutex
	begin      []time.Duration
	transition []time.Duration
}

func (t *redisTimings) DialHook(next redis.DialHook) redis.DialHook { return next }
func (t *redisTimings) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		start := time.Now()
		err := next(ctx, cmds)
		elapsed := time.Since(start)
		for _, cmd := range cmds {
			if samples := t.samples(cmd); samples != nil && cmd.Err() == nil {
				t.record(samples, elapsed)
			}
		}
		return err
	}
}

func (t *redisTimings) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		samples := t.samples(cmd)
		start := time.Now()
		err := next(ctx, cmd)
		if samples != nil && err == nil {
			t.record(samples, time.Since(start))
		}
		return err
	}
}

func (t *redisTimings) samples(cmd redis.Cmder) *[]time.Duration {
	args := cmd.Args()
	if len(args) < 5 || (cmd.Name() != "evalsha" && cmd.Name() != "eval") {
		return nil
	}
	first, _ := args[3].(string)
	second, _ := args[4].(string)
	if strings.HasPrefix(first, "limbo-release:") {
		switch {
		case strings.Contains(first, ":key:") && strings.Contains(second, ":op:"):
			return &t.begin
		case strings.Contains(first, ":op:") && strings.HasSuffix(second, ":leases"):
			return &t.transition
		}
	}
	return nil
}

func (t *redisTimings) record(samples *[]time.Duration, elapsed time.Duration) {
	t.mu.Lock()
	*samples = append(*samples, elapsed)
	t.mu.Unlock()
}
