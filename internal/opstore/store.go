package opstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/fsm"
	"limbo/internal/observe"
)

//go:embed lua/begin.lua
var beginSource string

//go:embed lua/transition.lua
var transitionSource string

var (
	beginScript      = redis.NewScript(beginSource)
	transitionScript = redis.NewScript(transitionSource)
	ErrMismatch      = errors.New("idempotency key already bound to another request")
	ErrNotFound      = errors.New("operation not found")
	ErrStale         = errors.New("operation attempt or version changed")
	ErrDeadline      = errors.New("resolution deadline reached")
)

type Response struct {
	Status int         `json:"status"`
	Header http.Header `json:"header"`
	Body   []byte      `json:"body"`
}

type Operation struct {
	ID          string    `redis:"id" json:"id"`
	Route       string    `redis:"route" json:"route"`
	Key         string    `redis:"key" json:"-"`
	RequestHash string    `redis:"request_hash" json:"-"`
	State       fsm.State `redis:"state" json:"state"`
	Attempt     int       `redis:"attempt" json:"attempt"`
	Version     int       `redis:"version" json:"version"`
	CreatedMS   int64     `redis:"created_ms" json:"created_ms"`
	UpdatedMS   int64     `redis:"updated_ms" json:"updated_ms"`
	LeaseMS     int64     `redis:"lease_ms" json:"lease_ms,omitempty"`
	Owner       string    `redis:"owner" json:"owner,omitempty"`
	Reason      string    `redis:"reason" json:"reason,omitempty"`
	ResolvedBy  string    `redis:"resolved_by" json:"resolved_by,omitempty"`
	ResponseRaw string    `redis:"response" json:"-"`
	UnknownMS   int64     `redis:"unknown_since_ms" json:"unknown_since_ms,omitempty"`
	DeadlineMS  int64     `redis:"deadline_ms" json:"deadline_ms,omitempty"`
	DueMS       int64     `redis:"due_ms" json:"-"`
	JobID       string    `redis:"job_id" json:"-"`
	Probes      int       `redis:"probes" json:"probes,omitempty"`
	Absences    int       `redis:"absences" json:"-"`
	Strategy    int       `redis:"strategy" json:"-"`
	Replays     int       `redis:"replays" json:"replays,omitempty"`
}

func (o Operation) Response() (*Response, error) {
	var response *Response
	err := json.Unmarshal([]byte(o.ResponseRaw), &response)
	return response, err
}

type Store struct {
	db          *redis.Client
	prefix      string
	terminalTTL time.Duration
	metrics     *observe.Registry
	owner       string
	notify      map[string]bool
}

func New(db *redis.Client, prefix string) *Store {
	return &Store{db: db, prefix: prefix, terminalTTL: 7 * 24 * time.Hour, owner: NewID()}
}

func (s *Store) WithObservability(metrics *observe.Registry) *Store {
	s.metrics = metrics
	return s
}

// WithOutcomes queues final outcomes of once-UNKNOWN operations on these routes for webhook delivery.
func (s *Store) WithOutcomes(routes ...string) *Store {
	s.notify = make(map[string]bool, len(routes))
	for _, route := range routes {
		s.notify[route] = true
	}
	return s
}

func (s *Store) Metrics() *observe.Registry {
	return s.metrics
}

func NewID() string {
	return rand.Text()
}

func (s *Store) Begin(ctx context.Context, id, route, key, hash string, lease time.Duration, body BodyInput) (Operation, bool, error) {
	if key == "" {
		return s.begin(ctx, id, route, key, hash, s.binding(route, "\x00"+id), lease, body)
	}
	return s.begin(ctx, id, route, key, hash, s.binding(route, key), lease, body)
}

func (s *Store) begin(ctx context.Context, id, route, key, hash, binding string, lease time.Duration, body BodyInput) (Operation, bool, error) {
	values, err := beginScript.Run(ctx, s.db, []string{
		binding, s.op(id), s.prefix + "leases", s.prefix + "operations", s.history(id),
		s.body(id), s.prefix + "routes",
	}, s.prefix, id, route, key, hash, lease.Milliseconds(), body.Encrypted, body.TTL.Milliseconds(), s.owner).StringSlice()
	if err != nil {
		s.metrics.Increment("limbo_redis_errors_total", "operation", "begin")
		return Operation{}, false, err
	}
	switch values[0] {
	case "mismatch":
		return Operation{ID: values[1]}, false, ErrMismatch
	case "existing":
		existing, err := s.Get(ctx, values[1])
		if err == nil && (existing.State != fsm.Failed || existing.Reason != "not_applied") {
			s.metrics.Increment("limbo_dedupe_hits_total", "route", route)
		}
		return existing, false, err
	default:
		created, err := strconv.ParseInt(values[2], 10, 64)
		if err != nil {
			return Operation{}, false, err
		}
		expiry, err := strconv.ParseInt(values[3], 10, 64)
		if err != nil {
			return Operation{}, false, err
		}
		s.metrics.Transition(observe.Transition{ID: id, Route: route, From: "NEW", To: string(fsm.Inflight),
			Attempt: 1, Version: 1, Reason: "begin"})
		return Operation{
			ID: id, Route: route, Key: key, RequestHash: hash, State: fsm.Inflight,
			Attempt: 1, Version: 1, CreatedMS: created, LeaseMS: expiry, Owner: s.owner,
		}, true, nil
	}
}

func (s *Store) binding(route, key string) string {
	digest := sha256.Sum256([]byte(key))
	return s.prefix + "key:" + route + ":" + hex.EncodeToString(digest[:])
}

func (s *Store) Get(ctx context.Context, id string) (Operation, error) {
	result := s.db.HGetAll(ctx, s.op(id))
	fields, err := result.Result()
	if err != nil {
		s.metrics.Increment("limbo_redis_errors_total", "operation", "get")
		return Operation{}, err
	}
	if len(fields) == 0 {
		return Operation{}, ErrNotFound
	}
	var operation Operation
	if err := result.Scan(&operation); err != nil {
		return Operation{}, err
	}
	return operation, nil
}

func (s *Store) Apply(ctx context.Context, operation Operation, event fsm.Event, reason, by string, response *Response) error {
	_, err := s.Change(ctx, operation, event, reason, by, response, Options{MaxAgeMS: (15 * time.Minute).Milliseconds()})
	return err
}

type Progress struct {
	Probes   int `json:"probes"`
	Absences int `json:"absences"`
	Strategy int `json:"strategy"`
}

type Options struct {
	LeaseMS      int64     `json:"lease_ms"`
	MaxAgeMS     int64     `json:"max_age_ms"`
	DelayMS      int64     `json:"delay_ms"`
	BodyTTLMS    int64     `json:"body_ttl_ms"`
	ReplayKind   string    `json:"replay_kind,omitempty"`
	Progress     *Progress `json:"progress,omitempty"`
	Body         BodyInput `json:"-"`
	ExpiredLease bool      `json:"expired_lease,omitempty"`
	Actor        string    `json:"actor,omitempty"`
	Note         string    `json:"note,omitempty"`
	Owner        string    `json:"owner,omitempty"`
	RecheckMS    int64     `json:"recheck_ms,omitempty"`
	Notify       bool      `json:"notify,omitempty"`
}

func (s *Store) Reopen(ctx context.Context, operation Operation, lease time.Duration, body BodyInput) (Operation, error) {
	return s.Change(ctx, operation, fsm.Reopen, "client_retry", "", nil, Options{LeaseMS: lease.Milliseconds(), Body: body})
}

func (s *Store) Change(ctx context.Context, operation Operation, event fsm.Event, reason, by string, response *Response, options Options) (Operation, error) {
	to, ok := fsm.Next(operation.State, event)
	if !ok {
		return Operation{}, errors.New("invalid operation transition")
	}
	body, err := json.Marshal(response)
	if err != nil {
		return Operation{}, err
	}
	options.BodyTTLMS = options.Body.TTL.Milliseconds()
	options.Notify = s.notify[operation.Route]
	if to == fsm.Inflight {
		options.Owner = s.owner
	}
	params, err := json.Marshal(options)
	if err != nil {
		return Operation{}, err
	}
	version, err := transitionScript.Run(ctx, s.db, []string{
		s.op(operation.ID), s.prefix + "leases", s.prefix + "unknown", s.prefix + "outcomes", s.history(operation.ID),
		s.prefix + "due", s.body(operation.ID), s.prefix + "dlq", s.prefix + "operations", s.prefix + "recheck",
	}, operation.ID, string(operation.State), operation.Attempt, operation.Version,
		string(to), reason, by, string(body), s.terminalTTL.Milliseconds(), string(params), options.Body.Encrypted).Int()
	if err != nil {
		s.metrics.Increment("limbo_redis_errors_total", "operation", "transition")
		return Operation{}, err
	}
	if version == 0 {
		return Operation{}, ErrStale
	}
	if version == -1 {
		return Operation{}, ErrDeadline
	}
	from := operation.State
	operation.State, operation.Version, operation.Owner = to, version, options.Owner
	if to == fsm.Inflight {
		operation.Attempt++
	}
	s.metrics.Transition(observe.Transition{ID: operation.ID, Route: operation.Route, From: string(from), To: string(to),
		Attempt: operation.Attempt, Version: version, Reason: reason, By: by, UnknownSince: operation.UnknownMS})
	return operation, nil
}

func (s *Store) op(id string) string {
	return s.prefix + "op:" + id
}

func (s *Store) history(id string) string {
	return s.op(id) + ":history"
}
