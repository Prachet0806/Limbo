// Package demo sends calls to a real API through Limbo while a proxy drops
// some of its replies, then checks that each call took effect exactly once.
package demo

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
	mathrand "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/config"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
	"limbo/internal/sched"
)

type Demo struct {
	Upstream string // name shown in the report
	Origin   string
	Policy   string
	Calls    int
	Clients  int
	Drop     int // percentage of replies to drop
	// Request builds the numbered call. It must be the same request every time.
	Request func(ctx context.Context, limbo, runID string, number int) (*http.Request, error)
	// Count asks the upstream directly how many effects each numbered call had.
	Count func(ctx context.Context, runID string) (map[string]int, error)
}

func (d Demo) Run(ctx context.Context, out io.Writer, db *redis.Client) (failure error) {
	if d.Calls < 1 || d.Drop < 0 || d.Drop > 100 {
		return errors.New("the number of calls must be positive and drop must be from 0 to 100")
	}
	if err := db.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("connect to Redis: %w", err)
	}
	origin, err := url.Parse(d.Origin)
	if err != nil {
		return err
	}
	var dropped atomic.Int64
	var lastError atomic.Value
	faults := httptest.NewServer(&httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(origin) },
		// The upstream has already acted by the time its reply gets here.
		ModifyResponse: func(r *http.Response) error {
			if r.StatusCode >= 400 {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return err
				}
				_ = r.Body.Close()
				r.Body = io.NopCloser(bytes.NewReader(body))
				lastError.Store(fmt.Sprintf("%s %.400s", r.Status, strings.Join(strings.Fields(string(body)), " ")))
			}
			if mathrand.IntN(100) < d.Drop {
				dropped.Add(1)
				return errors.New("reply dropped")
			}
			return nil
		},
		ErrorHandler: func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) },
	})
	defer faults.Close()

	policy, err := config.Decode(strings.NewReader(d.Policy))
	if err != nil {
		return err
	}
	policy.Routes[0].Upstream.URL = faults.URL
	bodyKey := make([]byte, 32)
	_, _ = rand.Read(bodyKey)
	aead, err := opstore.NewCipher(bodyKey)
	if err != nil {
		return err
	}
	runID := opstore.NewID()
	prefix := "limbo-demo:" + runID + ":"
	defer func() { failure = errors.Join(failure, removeKeys(db, prefix)) }()
	store := opstore.New(db, prefix)
	resolving, stopResolver := context.WithCancel(ctx)
	resolverDone := make(chan struct{})
	go func() {
		defer close(resolverDone)
		sched.New(store, policy.Routes, aead).Run(resolving)
	}()
	defer func() { stopResolver(); <-resolverDone }()
	limbo := httptest.NewServer(proxy.New(policy.Routes, store, "", aead))
	defer limbo.Close()

	outcomes := make([]string, d.Calls)
	next := make(chan int)
	var stopped atomic.Bool
	var workers sync.WaitGroup
	for range d.Clients {
		workers.Go(func() {
			for i := range next {
				outcomes[i] = d.call(ctx, limbo.URL, policy.Routes[0].Idempotency.Header, runID, i)
				if !strings.HasPrefix(outcomes[i], "confirmed") {
					stopped.Store(true)
				}
			}
		})
	}
	sent := 0
	for ; sent < d.Calls && !stopped.Load(); sent++ {
		next <- sent
	}
	close(next)
	workers.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	effects, err := d.Count(ctx, runID)
	if err != nil {
		return err
	}
	reported := map[string]int{}
	for _, outcome := range outcomes[:sent] {
		reported[outcome]++
	}
	total, missing := 0, 0
	for i := range sent {
		count := effects[strconv.Itoa(i)]
		total += count
		if count == 0 {
			missing++
		}
	}
	duplicates := total - (sent - missing)
	line := func(label string, value any) { fmt.Fprintf(out, "%-38s %v\n", label+":", value) }
	line("Requests sent", sent)
	line("Replies dropped", dropped.Load())
	for _, outcome := range slices.Sorted(maps.Keys(reported)) {
		line("Limbo reported "+outcome, reported[outcome])
	}
	line("Found at "+d.Upstream, fmt.Sprintf("%d (%d duplicate, %d missing)", total, duplicates, missing))
	line("Run ID in the metadata", runID)
	if last := lastError.Load(); last != nil {
		line("Last error from "+d.Upstream, last)
	}
	if confirmed := reported["confirmed live"] + reported["confirmed key_replay"]; confirmed != d.Calls || duplicates != 0 || missing != 0 {
		return fmt.Errorf("want %d confirmed, got %d with %d duplicate and %d missing", d.Calls, confirmed, duplicates, missing)
	}
	return nil
}

// call repeats one request with the same key until Limbo reports a final outcome.
func (d Demo) call(ctx context.Context, limbo, keyHeader, runID string, number int) string {
	for ctx.Err() == nil {
		request, err := d.Request(ctx, limbo, runID, number)
		if err != nil {
			return err.Error()
		}
		request.Header.Set(keyHeader, runID+"-"+strconv.Itoa(number))
		request.Header.Set("Prefer", "wait=5")
		response, err := http.DefaultClient.Do(request)
		if err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			switch outcome := response.Header.Get("X-Limbo-Outcome"); outcome {
			case "confirmed":
				return "confirmed " + response.Header.Get("X-Limbo-Resolved-By")
			case "failed":
				return "failed with status " + strconv.Itoa(response.StatusCode)
			case "unresolved":
				return outcome
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	return "no answer"
}

func removeKeys(db *redis.Client, prefix string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	keys := db.Scan(ctx, 0, prefix+"*", 500).Iterator()
	for keys.Next(ctx) {
		if err := db.Del(ctx, keys.Val()).Err(); err != nil {
			return err
		}
	}
	return keys.Err()
}
