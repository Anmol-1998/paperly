.PHONY: build test test-race fmt lint vet check client-check migrate-up migrate-down migrate-reset compose-up compose-down

build:
	go build ./...

test:
	go test ./...

test-race:
	go test -race ./...

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './vendor/*')

vet:
	go vet ./...

lint:
	test -z "$$(gofmt -l .)"
	go vet ./...

check:
	$(MAKE) lint
	go test ./...

client-check:
	docker compose config --quiet
	docker compose -f compose.yaml -f compose.test.yaml run --build --rm test
	docker compose up -d --build
	curl --fail --silent --show-error --retry 20 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/healthz >/dev/null
	curl --fail --silent --show-error http://127.0.0.1:8080/readyz >/dev/null
	curl --fail --silent --show-error http://127.0.0.1:8080/ >/dev/null
	curl --fail --silent --show-error http://127.0.0.1:8080/login >/dev/null
	curl --fail --silent --show-error --dump-header - --output /dev/null http://127.0.0.1:8080/ | tr -d '\r' | awk 'BEGIN { found=0 } tolower($$1)=="content-security-policy:" { found=1 } END { exit !found }'

migrate-up:
	go run ./cmd/migrate up

migrate-down:
	go run ./cmd/migrate down

migrate-reset:
	go run ./cmd/migrate down-to 0
	go run ./cmd/migrate up

compose-up:
	docker compose up --build

compose-down:
	docker compose down
