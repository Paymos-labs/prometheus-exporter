BINARY    := paymos-exporter
PKG       := ./cmd/paymos-exporter
VERSION   ?= 1.0.0
COMMIT    ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo unknown)
LDFLAGS   := -s -w \
	-X github.com/Paymos-labs/prometheus-exporter/internal/version.Version=$(VERSION) \
	-X github.com/Paymos-labs/prometheus-exporter/internal/version.Commit=$(COMMIT) \
	-X github.com/Paymos-labs/prometheus-exporter/internal/version.BuildDate=$(BUILD_DATE)

.PHONY: all build test vet fmt lint docker clean

all: fmt vet test build

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) $(PKG)

test:
	go test -race -v ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

lint:
	@test -z "$$(gofmt -l .)" || (echo "Files need gofmt:" && gofmt -l . && exit 1)
	go vet ./...

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE) -t ghcr.io/paymos-labs/$(BINARY):$(VERSION) .

clean:
	rm -rf bin coverage.out
