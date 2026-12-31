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

//go:embed lua/keep_unresolved.lua
var keepUnresolvedSource string

//go:embed lua/release.lua
var releaseSource string

var scheduleScript = redis.NewScript(scheduleSource)
var moveDueScript = redis.NewScript(moveDueSource)
var sweepScript = redis.NewScript(sweepSource)
var releaseScript = redis.NewScript(releaseSource)
var keepUnresolvedScript = redis.NewScript(keepUnresolvedSource)

// KeepUnresolved removes the expiry that older versions set on UNRESOLVED operations.
func (s *Store) KeepUnresolved(ctx context.Context) error {
	for cursor := uint64(0); ; {
		members, next, err := s.db.ZScan(ctx, s.prefix+"operations:state:UNRESOLVED", cursor, "", 128).Result()
		if err != nil {
			return err
		}
		args := []any{s.prefix}
		for i := 0; i < len(members); i += 2 { // ZSCAN returns each member followed by its score.
			args = append(args, members[i])
		}
		err = keepUnresolvedScript.Run(ctx, s.db, []string{s.prefix + "operations:expiry"}, args...).Err()
		if err != nil && !errors.Is(err, redis.Nil) {
			return err
		}
		if cursor = next; cursor == 0 {
			return nil
		}
	}
}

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

// Release returns a claimed job to the due set for a sidecar that knows its route.
func (s *Store) Release(ctx context.Context, job Job, delay time.Duration) error {
	return releaseScript.Run(ctx, s.db, []string{s.op(job.OpID), s.prefix + "due"},
		job.OpID, job.Version, job.ID, delay.Milliseconds()).Err()
}

func (s *Store) EnsureGroup(ctx context.Context) error {
	return s.ensureGroup(ctx, s.stream(), probeGroup)
}

func (s *Store) ensureGroup(ctx context.Context, stream, group string) error {
	err := s.db.XGroupCreateMkStream(ctx, stream, group, "0").Err()
	if err != nil && strings.HasPrefix(err.Error(), "BUSYGROUP ") {
		return nil
	}
	return err
}

// ReadJobs claims up to count jobs, waiting briefly when none are ready.
func (s *Store) ReadJobs(ctx context.Context, worker string, count int) ([]Job, error) {
	streams, err := s.db.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: probeGroup, Consumer: worker, Streams: []string{s.stream(), ">"},
		Count: int64(count), Block: 500 * time.Millisecond,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.parseJobs(ctx, streams[0].Messages)
}

func (s *Store) parseJobs(ctx context.Context, messages []redis.XMessage) ([]Job, error) {
	jobs := make([]Job, 0, len(messages))
	var discardErr error
	for _, message := range messages {
		job, err := parseJob(message)
		if err != nil {
			discardErr = errors.Join(discardErr, s.discardJob(ctx, message.ID))
			continue
		}
		jobs = append(jobs, *job)
	}
	return jobs, discardErr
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
	return s.ack(ctx, s.stream(), probeGroup, job.ID)
}

func (s *Store) ack(ctx context.Context, stream, group, id string) error {
	_, err := s.db.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.XAck(ctx, stream, group, id)
		pipe.XDel(ctx, stream, id)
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
		s.prefix + "operations", s.prefix + "dlq",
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
	jobs, err := s.parseJobs(ctx, items)
	return next, jobs, err
}

func (s *Store) Time(ctx context.Context) (time.Time, error) {
	return s.db.Time(ctx).Result()
}

func (s *Store) stream() string {
	return s.prefix + "probe"
}
