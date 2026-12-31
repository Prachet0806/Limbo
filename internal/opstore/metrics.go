package opstore

import (
	"context"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/observe"
)

func (s *Store) WriteMetrics(ctx context.Context, w io.Writer, routes []string) error {
	now, err := s.Time(ctx)
	if err != nil {
		return err
	}
	var active []observe.Unknown
	for cursor := uint64(0); ; {
		ids, next, err := s.db.SScan(ctx, s.prefix+"unknown", cursor, "", 128).Result()
		if err != nil {
			return err
		}
		reads := make([]*redis.SliceCmd, 0, len(ids))
		_, err = s.db.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			for _, id := range ids {
				reads = append(reads, pipe.HMGet(ctx, s.op(id), "route", "unknown_since_ms", "state"))
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, read := range reads {
			val := read.Val()
			if val[2] != "UNKNOWN" {
				continue
			}
			route, routeOK := val[0].(string)
			raw, timeOK := val[1].(string)
			since, err := strconv.ParseInt(raw, 10, 64)
			if routeOK && timeOK && err == nil {
				age := time.Duration(now.UnixMilli()-since) * time.Millisecond
				active = append(active, observe.Unknown{Route: route, Age: age})
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	// Include routes that were removed from the policy but still have operations waiting.
	known, err := s.db.SMembers(ctx, s.prefix+"routes").Result()
	if err != nil {
		return err
	}
	counts := make(map[string]*redis.IntCmd)
	_, err = s.db.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, route := range slices.Concat(routes, known) {
			counts[route] = pipe.ZCard(ctx, s.prefix+"operations:route:"+route+":UNRESOLVED")
		}
		return nil
	})
	if err != nil {
		return err
	}
	unresolved := make(map[string]int64, len(counts))
	for route, count := range counts {
		unresolved[route] = count.Val()
	}
	return s.metrics.Write(w, routes, active, unresolved)
}
