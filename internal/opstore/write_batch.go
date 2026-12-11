package opstore

import (
	"context"

	"github.com/redis/go-redis/v9"
)

const maxWriteBatch = 32

type writeBatch struct {
	db     *redis.Client
	ctx    context.Context
	cancel context.CancelFunc
	queue  chan mutation
	done   chan struct{}
}

type mutation struct {
	ctx    context.Context
	script *redis.Script
	keys   []string
	args   []any
	result chan *redis.Cmd
}

// WithWriteBatching groups concurrent mutations before Redis flushes its AOF.
// Use a Redis client with automatic retries disabled. Call before serving
// requests and close the store after its callers stop.
func (s *Store) WithWriteBatching() *Store {
	if s.writes == nil {
		ctx, cancel := context.WithCancel(context.Background())
		s.writes = &writeBatch{
			db: s.db, ctx: ctx, cancel: cancel,
			queue: make(chan mutation, maxWriteBatch*2), done: make(chan struct{}),
		}
		go s.writes.run()
	}
	return s
}

// Close stops the write worker. The Redis client belongs to the caller.
func (s *Store) Close() {
	if s.writes != nil {
		s.writes.cancel()
		<-s.writes.done
	}
}

func (s *Store) mutate(ctx context.Context, script *redis.Script, keys []string, args ...any) *redis.Cmd {
	b := s.writes
	if b == nil {
		return script.Run(ctx, s.db, keys, args...)
	}
	if err := ctx.Err(); err != nil {
		return failedCommand(ctx, err)
	}
	req := mutation{ctx, script, keys, args, make(chan *redis.Cmd, 1)}
	select {
	case b.queue <- req:
	case <-ctx.Done():
		return failedCommand(ctx, ctx.Err())
	case <-b.ctx.Done():
		return failedCommand(ctx, b.ctx.Err())
	}
	select {
	case result := <-req.result:
		return result
	case <-ctx.Done():
		return failedCommand(ctx, ctx.Err())
	case <-b.ctx.Done():
		return failedCommand(ctx, b.ctx.Err())
	}
}

func failedCommand(ctx context.Context, err error) *redis.Cmd {
	cmd := redis.NewCmd(ctx)
	cmd.SetErr(err)
	return cmd
}

func (b *writeBatch) run() {
	defer close(b.done)
	var pending [maxWriteBatch]mutation
	for b.ctx.Err() == nil {
		select {
		case <-b.ctx.Done():
			return
		case pending[0] = <-b.queue:
		}
		count := 1
	drain:
		for count < len(pending) {
			select {
			case pending[count] = <-b.queue:
				count++
			default:
				break drain
			}
		}
		b.flush(pending[:count])
		clear(pending[:count])
	}
}

func (b *writeBatch) flush(pending []mutation) {
	if len(pending) == 1 {
		req := pending[0]
		if err := req.ctx.Err(); err != nil {
			req.result <- failedCommand(req.ctx, err)
			return
		}
		req.result <- req.script.Run(b.ctx, b.db, req.keys, req.args...)
		return
	}
	pipe := b.db.Pipeline()
	var replies [maxWriteBatch]*redis.Cmd
	for i, req := range pending {
		if err := req.ctx.Err(); err != nil {
			replies[i] = failedCommand(req.ctx, err)
			continue
		}
		replies[i] = req.script.EvalSha(b.ctx, pipe, req.keys, req.args...)
	}
	// Redis replies after the AOF flush with appendfsync always. Each caller
	// keeps waiting for its own reply before forwarding or reporting success.
	_, execErr := pipe.Exec(b.ctx)
	for i, req := range pending {
		cmd := replies[i]
		// A connection acquisition failure can leave commands without a reply
		// or a per-command error. Both scripts return non-nil values on success.
		if execErr != nil && cmd.Err() == nil && cmd.Val() == nil {
			cmd.SetErr(execErr)
		}
		// NOSCRIPT proves that Redis did not execute the mutation. A transport
		// error leaves the outcome unknown and must never trigger a resend.
		if redis.HasErrorPrefix(cmd.Err(), "NOSCRIPT") {
			if err := req.ctx.Err(); err != nil {
				cmd = failedCommand(req.ctx, err)
			} else {
				cmd = req.script.Eval(b.ctx, b.db, req.keys, req.args...)
			}
		}
		req.result <- cmd
	}
}
