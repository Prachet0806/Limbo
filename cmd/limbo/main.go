package main

import (
	"context"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"flag"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/admin"
	"limbo/internal/config"
	"limbo/internal/observe"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
	"limbo/internal/sched"
)

func main() {
	configPath := flag.String("config", "deploy/compose/limbo.yaml", "YAML policy path")
	listen := flag.String("listen", "127.0.0.1:8080", "client HTTP listen address")
	adminListen := flag.String("admin-listen", "127.0.0.1:9090", "admin HTTP listen address")
	statusBase := flag.String("status-base", "http://127.0.0.1:9090", "externally reachable admin origin")
	redisAddr := flag.String("redis", "127.0.0.1:6379", "Redis address")
	namespace := flag.String("namespace", "limbo:", "Redis key namespace")
	flag.Parse()
	token := os.Getenv("LIMBO_ADMIN_TOKEN")
	if token == "" {
		log.Fatal("LIMBO_ADMIN_TOKEN is required")
	}
	statusToken := os.Getenv("LIMBO_STATUS_TOKEN")
	if statusToken == token {
		log.Fatal("LIMBO_STATUS_TOKEN must differ from LIMBO_ADMIN_TOKEN")
	}
	policy, err := config.Load(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	var aead cipher.AEAD
	for _, route := range policy.Routes {
		if route.Body.Store {
			key, err := base64.StdEncoding.DecodeString(os.Getenv("LIMBO_BODY_KEY"))
			if err != nil || len(key) != 32 {
				log.Fatal("LIMBO_BODY_KEY must be a base64-encoded 32-byte key when body storage is enabled")
			}
			aead, err = opstore.NewCipher(key)
			if err != nil {
				log.Fatal(err)
			}
			break
		}
	}
	options, err := redisOptions(*redisAddr, os.Getenv("LIMBO_REDIS_URL"))
	if err != nil {
		log.Fatal(err)
	}
	db := redis.NewClient(options)
	defer db.Close()
	metrics := observe.New(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	store := opstore.New(db, *namespace).WithObservability(metrics)
	routes := make([]string, 0, len(policy.Routes))
	var webhooks []string
	for _, route := range policy.Routes {
		routes = append(routes, route.Name)
		if route.Webhook != nil {
			webhooks = append(webhooks, route.Name)
		}
	}
	store.WithOutcomes(webhooks...)
	servers := []*http.Server{
		{Addr: *listen, Handler: proxy.New(policy.Routes, store, *statusBase, aead), ReadHeaderTimeout: 5 * time.Second},
		{Addr: *adminListen, Handler: admin.New(store, token, statusToken, routes...), ReadHeaderTimeout: 5 * time.Second},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	resolverDone := make(chan struct{})
	go func() {
		defer close(resolverDone)
		sched.New(store, policy.Routes, aead).Run(ctx)
	}()
	failures := make(chan error, len(servers))
	addresses := make([]string, 0, len(servers))
	for _, server := range servers {
		listener, err := net.Listen("tcp", server.Addr)
		if err != nil {
			log.Fatal(err)
		}
		addresses = append(addresses, listener.Addr().String())
		go func() { failures <- server.Serve(listener) }()
	}
	log.Printf("limbo_listen proxy=%s admin=%s", addresses[0], addresses[1])
	select {
	case <-ctx.Done():
	case err := <-failures:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
		}
	}
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, server := range servers {
		_ = server.Shutdown(shutdown)
	}
	<-resolverDone
}

// redisOptions prefers a redis:// or rediss:// URL, which can carry credentials and TLS.
func redisOptions(address, rawURL string) (*redis.Options, error) {
	options := &redis.Options{Addr: address}
	if rawURL != "" {
		parsed, err := redis.ParseURL(rawURL)
		if err != nil {
			// The parse error can repeat the URL and its password.
			return nil, errors.New("LIMBO_REDIS_URL must be a valid redis:// or rediss:// URL")
		}
		options = parsed
	}
	// A retried write could run twice, and a CPU limit would shrink the default pool.
	options.MaxRetries = -1
	options.PoolSize = 2*sched.ProbeWorkers + 32
	return options, nil
}
