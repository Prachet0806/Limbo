package opstore

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/failpoint"
)

//go:embed lua/schedule.lua
var scheduleSource string

//go:embed lua/move_due.lua
var moveDueSource string

//go:embed lua/sweep.lua
var sweepSource string

var scheduleScript = redis.NewScript(scheduleSource)
var moveDueScript = redis.NewScript(moveDueSource)
var sweepScript = redis.NewScript(sweepSource)

const probeGroup = "probers"

type Job struct {
	ID      string
	OpID    string
	Version int
}

func (s *Store) Schedule(ctx context.Context, operation Operation) error {
	if failpoint.Mutant("skip_scheduling") {
		return nil
	}
	return scheduleScript.Run(ctx, s.db, []string{s.op(operation.ID), s.prefix + "due"},
		operation.ID, operation.Version).Err()
}

func (s *Store) MoveDue(ctx context.Context) error {
	moved, err := moveDueScript.Run(ctx, s.db, []string{s.prefix + "due", s.stream()}, s.prefix, 128).Int()
	if err == nil && moved > 0 {
		failpoint.Hit("after_probe_enqueued")
	}
	return err
}

func (s *Store) EnsureGroup(ctx context.Context) error {
	err := s.db.XGroupCreateMkStream(ctx, s.stream(), probeGroup, "0").Err()
	if err != nil && strings.HasPrefix(err.Error(), "BUSYGROUP ") {
		return nil
	}
	return err
}

func (s *Store) ReadJob(ctx context.Context, worker string) (*Job, error) {
	streams, err := s.db.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: probeGroup, Consumer: worker, Streams: []string{s.stream(), ">"},
		Count: 1, Block: 100 * time.Millisecond,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(streams) == 0 || len(streams[0].Messages) == 0 {
		return nil, nil
	}
	message := streams[0].Messages[0]
	job, err := parseJob(message)
	if err != nil {
		return nil, s.discardJob(ctx, message.ID)
	}
	return job, nil
}

func parseJob(message redis.XMessage) (*Job, error) {
	id, ok := message.Values["id"].(string)
	version, err := strconv.Atoi(fmt.Sprint(message.Values["version"]))
	if !ok || id == "" || err != nil || version < 1 {
		return nil, errors.New("invalid probe stream message")
	}
	return &Job{ID: message.ID, OpID: id, Version: version}, nil
}

func (s *Store) discardJob(ctx context.Context, id string) error {
	if err := s.Ack(ctx, Job{ID: id}); err != nil {
		return fmt.Errorf("discard malformed probe stream entry %s: %w", id, err)
	}
	slog.Warn("discarded malformed probe stream entry", "stream_id", id)
	return nil
}

func (s *Store) Ack(ctx context.Context, job Job) error {
	_, err := s.db.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.XAck(ctx, s.stream(), probeGroup, job.ID)
		pipe.XDel(ctx, s.stream(), job.ID)
		return nil
	})
	return err
}

func (s *Store) Sweep(ctx context.Context, cursor string) (string, []string, error) {
	mode := "repair"
	if failpoint.Mutant("skip_scheduling") {
		mode = "skip"
	}
	results, err := sweepScript.Run(ctx, s.db, []string{
		s.prefix + "leases", s.prefix + "unknown", s.prefix + "due", s.stream(),
		s.prefix + "operations", s.prefix + "events", s.prefix + "dlq",
	}, s.prefix, cursor, mode).StringSlice()
	if err != nil {
		return cursor, nil, err
	}
	return results[0], results[1:], nil
}

func (s *Store) Reclaim(ctx context.Context, consumer, cursor string, minIdle time.Duration) (string, []Job, error) {
	items, next, err := s.db.XAutoClaim(ctx, &redis.XAutoClaimArgs{
		Stream: s.stream(), Group: probeGroup, Consumer: consumer, MinIdle: minIdle, Start: cursor, Count: 16,
	}).Result()
	if err != nil {
		return cursor, nil, err
	}
	jobs := make([]Job, 0, len(items))
	var discardErr error
	for _, item := range items {
		job, parseErr := parseJob(item)
		if parseErr != nil {
			discardErr = errors.Join(discardErr, s.discardJob(ctx, item.ID))
			continue
		}
		jobs = append(jobs, *job)
	}
	return next, jobs, discardErr
}

func (s *Store) Time(ctx context.Context) (time.Time, error) {
	return s.db.Time(ctx).Result()
}

func (s *Store) stream() string {
	return s.prefix + "probe"
}
