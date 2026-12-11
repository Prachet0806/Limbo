package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

func diagnostic(target, method, key string, admin bool, timeout time.Duration) error {
	var body io.Reader
	if key != "" {
		data, err := json.Marshal(map[string]string{"client_ref": key})
		if err != nil {
			return err
		}
		body = strings.NewReader(string(data))
	}
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		return err
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("Content-Type", "application/json")
	}
	if admin {
		if req.URL.Hostname() != "127.0.0.1" && req.URL.Hostname() != "localhost" {
			return fmt.Errorf("admin diagnostics require a loopback URL")
		}
		req.Header.Set("Authorization", "Bearer "+os.Getenv("LIMBO_ADMIN_TOKEN"))
	}
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	fmt.Printf("status=%d outcome=%s id=%s\n", resp.StatusCode, resp.Header.Get("X-Limbo-Outcome"), resp.Header.Get("X-Limbo-Operation-Id"))
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}
