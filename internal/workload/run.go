package workload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type Settings struct {
	URL         string
	Prefix      string
	Calls       int
	Concurrency int
	Retries     int
	Keyed       bool
	Timeout     time.Duration
	Rate        int
	KeepAlive   bool
}

type Result struct {
	Ref         string        `json:"ref"`
	OperationID string        `json:"operation_id,omitempty"`
	Outcome     string        `json:"outcome,omitempty"`
	Status      int           `json:"status"`
	Sends       int           `json:"sends"`
	Elapsed     time.Duration `json:"elapsed_ns"`
}

func Run(ctx context.Context, settings Settings) ([]Result, error) {
	if settings.Calls < 1 || settings.Concurrency < 1 || settings.Retries < 0 || settings.Timeout <= 0 ||
		settings.Rate < 0 || settings.Rate > 100000 {
		return nil, errors.New("invalid workload settings")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableKeepAlives = !settings.KeepAlive
	transport.MaxIdleConnsPerHost = settings.Concurrency
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: settings.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	results := make([]Result, settings.Calls)
	items := make(chan int)
	var workers sync.WaitGroup
	for range min(settings.Concurrency, settings.Calls) {
		workers.Go(func() {
			for index := range items {
				ref := settings.Prefix + strconv.Itoa(index+1)
				results[index] = send(ctx, client, settings, ref)
			}
		})
	}
	started := time.Now()
	for index := range results {
		if settings.Rate > 0 {
			releaseAt := started.Add(time.Duration(index) * time.Second / time.Duration(settings.Rate))
			if delay := time.Until(releaseAt); delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
				}
			}
		}
		select {
		case <-ctx.Done():
			close(items)
			workers.Wait()
			return nil, ctx.Err()
		case items <- index:
		}
	}
	close(items)
	workers.Wait()
	return results, ctx.Err()
}

func send(ctx context.Context, client *http.Client, settings Settings, ref string) Result {
	started := time.Now()
	body, _ := json.Marshal(map[string]string{"client_ref": ref})
	result := Result{Ref: ref}
	for i := 0; i <= settings.Retries; i++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, settings.URL, bytes.NewReader(body))
		if err != nil {
			break
		}
		request.Header.Set("Content-Type", "application/json")
		request.GetBody = nil
		if settings.Keyed {
			request.Header.Set("Idempotency-Key", ref)
		}
		result.Sends++
		response, err := client.Do(request)
		if err != nil {
			continue
		}
		_, readErr := io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if readErr != nil {
			continue
		}
		result.Status = response.StatusCode
		result.OperationID = response.Header.Get("X-Limbo-Operation-Id")
		result.Outcome = response.Header.Get("X-Limbo-Outcome")
		if response.StatusCode < 500 || result.Outcome != "" {
			break
		}
	}
	result.Elapsed = time.Since(started)
	return result
}

type EffectCounts struct {
	Calls             int `json:"calls"`
	AppliedOperations int `json:"applied_operations"`
	DuplicateEffects  int `json:"duplicate_effects"`
	Unapplied         int `json:"unapplied"`
	Unknown           int `json:"unknown"`
}

func Count(ctx context.Context, client *http.Client, effectsURL string, results []Result) (EffectCounts, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, effectsURL, nil)
	if err != nil {
		return EffectCounts{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return EffectCounts{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return EffectCounts{}, fmt.Errorf("effect log returned %s", response.Status)
	}
	var log struct {
		Effects []struct {
			Ref string `json:"client_ref"`
		} `json:"effects"`
	}
	if err := json.NewDecoder(response.Body).Decode(&log); err != nil {
		return EffectCounts{}, err
	}
	byRef := make(map[string]int, len(results))
	for _, entry := range log.Effects {
		byRef[entry.Ref]++
	}
	counts := EffectCounts{Calls: len(results)}
	for _, result := range results {
		if count := byRef[result.Ref]; count > 0 {
			counts.AppliedOperations++
			counts.DuplicateEffects += count - 1
		} else {
			counts.Unapplied++
		}
		if result.Outcome == "unknown" {
			counts.Unknown++
		}
	}
	return counts, nil
}
