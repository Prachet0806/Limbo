package main

import (
	"strings"
	"testing"
)

func TestRedisOptions(t *testing.T) {
	options, err := redisOptions("ignored:1", "rediss://app:secret@redis.example:6380/2?max_retries=5")
	if err != nil || options.Addr != "redis.example:6380" || options.Username != "app" || options.Password != "secret" ||
		options.DB != 2 || options.TLSConfig == nil || options.MaxRetries != -1 {
		t.Fatalf("options=%+v err=%v", options, err)
	}
	if options, err = redisOptions("127.0.0.1:6379", ""); err != nil || options.Addr != "127.0.0.1:6379" || options.MaxRetries != -1 {
		t.Fatalf("options=%+v err=%v", options, err)
	}
	if _, err := redisOptions("", "http://app:secret@redis"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("invalid URL error: %v", err)
	}
}
