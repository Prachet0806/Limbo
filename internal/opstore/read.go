package opstore

import (
	"context"
	"errors"

	"github.com/redis/go-redis/v9"
	"limbo/internal/fsm"
)

func (s *Store) Ping(ctx context.Context) error {
	return s.db.Ping(ctx).Err()
}

func (s *Store) GetByKey(ctx context.Context, route, key string) (Operation, error) {
	id, err := s.db.Get(ctx, s.binding(route, key)).Result()
	if errors.Is(err, redis.Nil) {
		return Operation{}, ErrNotFound
	}
	if err != nil {
		return Operation{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) HasDispatch(ctx context.Context, operation Operation) (bool, error) {
	_, err := s.db.ZScore(ctx, s.prefix+"due", operation.ID).Result()
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, redis.Nil) || operation.JobID == "" {
		return false, errIfMissing(err)
	}
	items, err := s.db.XRangeN(ctx, s.stream(), operation.JobID, operation.JobID, 1).Result()
	return len(items) != 0, err
}

func errIfMissing(err error) error {
	if errors.Is(err, redis.Nil) {
		return nil
	}
	return err
}

func (s *Store) History(ctx context.Context, id string) ([]map[string]any, error) {
	events, err := s.db.XRange(ctx, s.history(id), "-", "+").Result()
	if err != nil {
		return nil, err
	}
	history := make([]map[string]any, 0, len(events))
	for _, event := range events {
		history = append(history, event.Values)
	}
	return history, nil
}

func (s *Store) List(ctx context.Context, state fsm.State, route string, limit int) ([]Operation, error) {
	const batch = 128
	operations := make([]Operation, 0, min(max(0, limit), batch))
	if limit <= 0 {
		return operations, nil
	}
	index := s.prefix + "operations"
	if state != "" || route != "" {
		marker, err := s.db.Get(ctx, index+":indexed").Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, err
		}
		if marker == "done" {
			switch {
			case route != "" && state != "":
				index += ":route:" + route + ":" + string(state)
			case route != "":
				index += ":route:" + route
			default:
				index += ":state:" + string(state)
			}
		}
	}
	for offset := int64(0); ; offset += batch {
		ids, err := s.db.ZRevRange(ctx, index, offset, offset+batch-1).Result()
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return operations, nil
		}
		reads := make([]*redis.SliceCmd, 0, len(ids))
		_, err = s.db.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			for _, id := range ids {
				// The list never returns cached response bodies.
				reads = append(reads, pipe.HMGet(ctx, s.op(id), "id", "route", "key", "request_hash",
					"state", "attempt", "version", "created_ms", "updated_ms", "lease_ms", "owner",
					"reason", "resolved_by", "unknown_since_ms", "deadline_ms", "due_ms", "job_id",
					"probes", "absences", "strategy", "replays"))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		for _, read := range reads {
			if read.Val()[0] == nil {
				continue
			}
			var operation Operation
			if err := read.Scan(&operation); err != nil {
				return nil, err
			}
			if (state == "" || operation.State == state) && (route == "" || operation.Route == route) {
				operations = append(operations, operation)
				if len(operations) == limit {
					return operations, nil
				}
			}
		}
		if len(ids) < batch {
			return operations, nil
		}
	}
}
