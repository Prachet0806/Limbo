package sched

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"limbo/internal/config"
	"limbo/internal/opstore"
)

const (
	webhookTimeout = 5 * time.Second
	webhookRetry   = 10 * time.Second
	webhookExpiry  = 24 * time.Hour
)

var webhookClient = &http.Client{
	Timeout:       webhookTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// notify delivers outcomes at least once. A failed delivery stays pending and is
// retried by whichever sidecar reclaims it, until it is a day old.
func (r *Resolver) notify(ctx context.Context, consumer string) {
	for ctx.Err() == nil {
		if err := r.store.EnsureOutcomeGroup(ctx); err == nil {
			break
		}
		wait(ctx, 200*time.Millisecond)
	}
	cursor := "0-0"
	for ctx.Err() == nil {
		next, outcomes, err := r.store.ReclaimOutcomes(ctx, consumer, cursor, webhookRetry)
		cursor = next
		if err == nil {
			var fresh []opstore.Outcome
			fresh, err = r.store.ReadOutcomes(ctx, consumer)
			outcomes = append(outcomes, fresh...)
		}
		var deliveries sync.WaitGroup
		for _, outcome := range outcomes {
			deliveries.Go(func() { r.deliver(ctx, outcome) })
		}
		deliveries.Wait()
		if err != nil && ctx.Err() == nil {
			log.Printf("read outcomes: %v", err)
			wait(ctx, 200*time.Millisecond)
		}
	}
}

func (r *Resolver) deliver(ctx context.Context, outcome opstore.Outcome) {
	expired := time.Since(time.UnixMilli(outcome.TimeMS)) > webhookExpiry
	route := r.routes[outcome.Route]
	if route == nil && !expired {
		return // Another sidecar's policy has this route.
	}
	if route != nil && route.Webhook != nil {
		if err := post(ctx, route.Webhook, outcome); err != nil {
			if ctx.Err() == nil {
				log.Printf("webhook for operation %s: %v", outcome.OperationID, err)
			}
			if !expired {
				return
			}
			log.Printf("dropped webhook for operation %s after %s", outcome.OperationID, webhookExpiry)
		}
	}
	if err := r.store.AckOutcome(ctx, outcome); err != nil && ctx.Err() == nil {
		log.Printf("ack webhook: %v", err)
	}
}

func post(ctx context.Context, hook *config.Webhook, outcome opstore.Outcome) error {
	body, err := json.Marshal(outcome)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if hook.CredentialEnv != "" {
		credential := os.Getenv(hook.CredentialEnv)
		if credential == "" {
			return fmt.Errorf("%s is not set", hook.CredentialEnv)
		}
		request.Header.Set("Authorization", "Bearer "+credential)
	}
	response, err := webhookClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("receiver returned %s", response.Status)
	}
	return nil
}
