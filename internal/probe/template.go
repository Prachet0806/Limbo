package probe

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"limbo/internal/config"
	"limbo/internal/opstore"
)

func lookup(value any, path string) (any, bool) {
	for len(path) > 0 {
		switch path[0] {
		case '.':
			path = path[1:]
			end := strings.IndexAny(path, ".[")
			if end == -1 {
				end = len(path)
			}
			object, ok := value.(map[string]any)
			if !ok {
				return nil, false
			}
			value, ok = object[path[:end]]
			if !ok {
				return nil, false
			}
			path = path[end:]
		case '[':
			end := strings.IndexByte(path, ']')
			if end == -1 {
				return nil, false
			}
			i, err := strconv.Atoi(path[1:end])
			array, ok := value.([]any)
			if err != nil || !ok || i < 0 || i >= len(array) {
				return nil, false
			}
			value, path = array[i], path[end+1:]
		default:
			return nil, false
		}
	}
	return value, true
}

func target(origin, template string, operation opstore.Operation, body []byte) (*url.URL, error) {
	base, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	var bodyObject any
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	_ = decoder.Decode(&bodyObject)
	var expanded strings.Builder
	last := 0
	query := strings.IndexByte(template, '?')
	for _, span := range config.TemplateVariable.FindAllStringSubmatchIndex(template, -1) {
		expanded.WriteString(template[last:span[0]])
		name := template[span[2]:span[3]]
		var substitution string
		switch name {
		case "Key":
			substitution = operation.Key
		case "OpID":
			substitution = operation.ID
		case "Route":
			substitution = operation.Route
		case "Attempt":
			substitution = strconv.Itoa(operation.Attempt)
		default:
			value, exists := lookup(bodyObject, strings.TrimPrefix(name, "Body"))
			switch value.(type) {
			case string, json.Number, bool:
				substitution = fmt.Sprint(value)
			default:
				return nil, fmt.Errorf("probe variable %s is missing or not a scalar", name)
			}
			if !exists {
				return nil, fmt.Errorf("missing probe variable %s", name)
			}
		}
		if query >= 0 && span[0] > query {
			expanded.WriteString(url.QueryEscape(substitution))
		} else if substitution == "." || substitution == ".." {
			// PathEscape keeps dots, and URL resolution would turn them into a parent path.
			return nil, fmt.Errorf("probe variable %s is a dot segment", name)
		} else {
			expanded.WriteString(url.PathEscape(substitution))
		}
		last = span[1]
	}
	expanded.WriteString(template[last:])
	reference, err := url.Parse(expanded.String())
	if err != nil {
		return nil, err
	}
	destination := base.ResolveReference(reference)
	if destination.Scheme != base.Scheme || !strings.EqualFold(destination.Host, base.Host) ||
		destination.User != nil || destination.Fragment != "" {
		return nil, errors.New("probe URL leaves the upstream origin")
	}
	return destination, nil
}
