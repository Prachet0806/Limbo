package opstore

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

//go:embed lua/claim_rechecks.lua
var claimRechecksSource string

var claimRechecksScript = redis.NewScript(claimRechecksSource)

const notifyGroup = "notifiers"

// Outcome is the webhook payload. Delivery repeats until acknowledged, so receivers
// should ignore an operation ID and version they have already handled.
type Outcome struct {
	StreamID    string `json:"-"`
	OperationID string `json:"operation_id"`
	Route       string `json:"route"`
	State       string `json:"state"`
	Version     int    `json:"version"`
	Reason      string `json:"reason"`
	ResolvedBy  string `json:"resolved_by,omitempty"`
	TimeMS      int64  `json:"ts_ms"`
}

func (s *Store) EnsureOutcomeGroup(ctx context.Context) error {
	return s.ensureGroup(ctx, s.prefix+"outcomes", notifyGroup)
}

// ReadOutcomes claims new outcomes, waiting up to a second when there are none.
func (s *Store) ReadOutcomes(ctx context.Context, consumer string) ([]Outcome, error) {
	streams, err := s.db.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: notifyGroup, Consumer: consumer, Streams: []string{s.prefix + "outcomes", ">"},
		Count: 16, Block: time.Second,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseOutcomes(streams[0].Messages), nil
}

// ReclaimOutcomes claims deliveries that failed or were abandoned at least minIdle ago.
func (s *Store) ReclaimOutcomes(ctx context.Context, consumer, cursor string, minIdle time.Duration) (string, []Outcome, error) {
	messages, next, err := s.db.XAutoClaim(ctx, &redis.XAutoClaimArgs{
		Stream: s.prefix + "outcomes", Group: notifyGroup, Consumer: consumer, MinIdle: minIdle, Start: cursor, Count: 16,
	}).Result()
	if err != nil {
		return cursor, nil, err
	}
	return next, parseOutcomes(messages), nil
}

func parseOutcomes(messages []redis.XMessage) []Outcome {
	outcomes := make([]Outcome, 0, len(messages))
	for _, message := range messages {
		text := func(name string) string { return fmt.Sprint(message.Values[name]) }
		version, _ := strconv.Atoi(text("version"))
		ts, _ := strconv.ParseInt(text("ts_ms"), 10, 64)
		outcomes = append(outcomes, Outcome{StreamID: message.ID, OperationID: text("id"), Route: text("route"),
			State: text("state"), Version: version, Reason: text("reason"), ResolvedBy: text("resolved_by"), TimeMS: ts})
	}
	return outcomes
}

func (s *Store) AckOutcome(ctx context.Context, outcome Outcome) error {
	return s.ack(ctx, s.prefix+"outcomes", notifyGroup, outcome.StreamID)
}

// ClaimRechecks returns due operation IDs and hides them from other sidecars for the lease.
func (s *Store) ClaimRechecks(ctx context.Context, limit int, lease time.Duration) ([]string, error) {
	return claimRechecksScript.Run(ctx, s.db, []string{s.prefix + "recheck"}, limit, lease.Milliseconds()).StringSlice()
}

func (s *Store) FinishRecheck(ctx context.Context, id string) error {
	return s.db.ZRem(ctx, s.prefix+"recheck", id).Err()
}
