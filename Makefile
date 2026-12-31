COMPOSE := docker compose -f deploy/compose/compose.yaml

.PHONY: test race baseline compose-up compose-down explore demo chaos qualify stripe-demo razorpay-demo
test:
	go test ./...

race:
	go test -race ./...

compose-up:
	$(COMPOSE) up --build -d

compose-down:
	$(COMPOSE) down

baseline:
	go run ./bench -calls 10000 -concurrency 50 -prefix baseline-

explore:
	$(COMPOSE) up --wait redis
	mkdir -p bin out
	go build -tags failpoints -o bin/limbo ./cmd/limbo
	go build -o bin/limbo-explore ./cmd/limbo-explore
	./bin/limbo-explore -seeds 11,22,33 -mutants -report out/crash-report.md

demo:
	bash deploy/kind/demo.sh

chaos:
	bash deploy/kind/chaos.sh

qualify:
	$(COMPOSE) up --wait redis
	mkdir -p out
	go run ./bench -release > out/release-benchmark.json

stripe-demo:
	$(COMPOSE) up --wait redis
	go run ./demo/stripe

razorpay-demo:
	$(COMPOSE) up --wait redis
	go run ./demo/razorpay
