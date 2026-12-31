package probe

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"

	"limbo/internal/config"
	"limbo/internal/opstore"
)

type Result string

const (
	Found         Result = "found"
	Absent        Result = "absent"
	Indeterminate Result = "indeterminate"
)

func Run(ctx context.Context, route *config.Route, client *http.Client, operation opstore.Operation, body []byte) Result {
	location, err := target(route.Upstream.URL, route.Probe.URL, operation, body)
	if err != nil {
		return Indeterminate
	}
	request, err := http.NewRequestWithContext(ctx, route.Probe.Method, location.String(), nil)
	if err != nil || !Authorize(request, route) {
		return Indeterminate
	}
	response, err := client.Do(request)
	if err != nil {
		return Indeterminate
	}
	defer response.Body.Close()
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(raw) > limit {
		return Indeterminate
	}
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Indeterminate
	}
	found := matches(route.Probe.Found, response.StatusCode, payload)
	absent := route.Probe.Absence == "authoritative" && matches(route.Probe.Absent, response.StatusCode, payload)
	switch {
	case found && !absent:
		return Found
	case absent && !found:
		return Absent
	default:
		return Indeterminate
	}
}

func Authorize(request *http.Request, route *config.Route) bool {
	if route.Upstream.CredentialEnv == "" {
		return true
	}
	credential := os.Getenv(route.Upstream.CredentialEnv)
	if credential == "" {
		return false
	}
	if route.Upstream.CredentialScheme == "basic" {
		user, password, ok := strings.Cut(credential, ":")
		if !ok {
			return false
		}
		request.SetBasicAuth(user, password)
		return true
	}
	request.Header.Set("Authorization", "Bearer "+credential)
	return true
}

func matches(match config.MatchJSON, status int, payload any) bool {
	if match.Status != status {
		return false
	}
	value, exists := lookup(payload, match.Path[1:])
	if match.Exists != nil {
		return exists == *match.Exists
	}
	array, ok := value.([]any)
	return ok && exists && match.Length != nil && len(array) == *match.Length
}
