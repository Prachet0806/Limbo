package opstore

import (
	"context"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

func (s *Store) Ledger(ctx context.Context, since time.Duration) (map[string]map[string]int64, error) {
	now, err := s.Time(ctx)
	if err != nil {
		return nil, err
	}
	routes, err := s.db.SMembers(ctx, s.prefix+"routes").Result()
	if err != nil {
		return nil, err
	}
	from, end := now.Add(-since).Unix()/3600, now.Unix()/3600
	result := make(map[string]map[string]int64, len(routes))
	for _, route := range routes {
		stats := make(map[string]int64)
		keys := make([]*redis.MapStringStringCmd, 0, end-from+1)
		_, err := s.db.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			for hour := from; hour <= end; hour++ {
				keys = append(keys, pipe.HGetAll(ctx, s.prefix+"ledger:"+route+":"+strconv.FormatInt(hour, 10)))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			for field, raw := range key.Val() {
				count, err := strconv.ParseInt(raw, 10, 64)
				if err != nil {
					return nil, err
				}
				stats[field] += count
			}
		}
		result[route] = stats
	}
	return result, nil
}
