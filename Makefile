.PHONY: all build install test test-race lint gen web web-test docker up down dev-fake test-live eval-reviewer bench clean

all: build

build:
	go build -o bin/factory ./cmd/factory

# Puts `factory` on your PATH (in $(shell go env GOPATH)/bin) for `factory add .`.
install:
	go install ./cmd/factory

test:
	go test ./...

test-race:
	go test -race ./...

lint:
	go vet ./...
	@test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; exit 1)

# Regenerate the TypeScript client from api/openapi.yaml.
gen:
	cd web && corepack pnpm gen

web:
	cd web && corepack pnpm install && corepack pnpm build

web-test:
	cd web && corepack pnpm typecheck && corepack pnpm test

docker:
	docker build -f deploy/Dockerfile -t thefactory:local .

up:
	docker compose up -d --build

down:
	docker compose down

# Run the server on the host with scripted fake agents (no CLIs, no sign-in).
dev-fake: build
	FACTORY_FAKE_BACKENDS=1 ./bin/factory serve -data ./.dev-data -sources ./sources -web ./web/dist -skills ./factory-skills -smoke ./smoke/smoke.cjs -listen 127.0.0.1:7777

# Adapter tests against the real, signed-in CLIs on this machine. Uses a
# little of your plan; runs only when asked.
test-live:
	FACTORY_LIVE=1 go test ./internal/backend/ -run Live -v -count=1

# Measuring the factory (docs/metrics.md). Both use the real, signed-in
# claude CLI and your plan quota; run them after changing a skill, a model
# mapping or the pinned CLI. EVAL_CASES=a,b or BENCH_ONLY=a,b run a subset;
# EVAL_WRITE_BASELINE=1 or BENCH_WRITE_BASELINE=1 save a new baseline.
eval-reviewer:
	FACTORY_LIVE=1 go test ./internal/engine/ -run TestLiveReviewerEval -v -count=1 -timeout 6h

bench:
	scripts/bench.sh

clean:
	rm -rf bin .dev-data
