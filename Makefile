BINARY := bin/newborn
VERSION := $(shell cat VERSION)

# Build with the same constraints the container uses.
GOFLAGS := -trimpath
LDFLAGS := -s -w -X main.Version=$(VERSION)
export CGO_ENABLED := 0

.PHONY: all build test test-race vet fmt lint compose-up compose-down compose-logs clean version

all: build

build:
	@mkdir -p bin
	GOMAXPROCS=2 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/newborn
	@echo "built $(BINARY) ($$(du -h $(BINARY) | cut -f1))"

test:
	GOMAXPROCS=2 go test ./...

test-race:
	GOMAXPROCS=2 go test -race ./...

vet:
	go vet ./...

fmt:
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then echo "needs gofmt:"; echo "$$files"; exit 1; fi

lint: vet fmt

compose-up:
	cd deploy && docker compose up -d --build
	cd deploy && docker compose ps

compose-down:
	cd deploy && docker compose down

compose-logs:
	docker logs --tail 100 -f newborn-tracker

clean:
	rm -rf bin

version:
	@echo $(VERSION)
