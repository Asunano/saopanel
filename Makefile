SHELL := /bin/bash

APP        := saopanel
BIN        := bin
GO         ?= go
VERSION    ?= 0.1.0-dev
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -s -w \
	-X main.Version=$(VERSION) \
	-X main.Commit=$(COMMIT) \
	-X main.BuildTime=$(BUILD_TIME)

GOTAGS_DEV := dev

.PHONY: all build build-dev test vet fmt tidy lint-arch clean help

all: build

## build: release binaries (no -dev flag compiled in)
build:
	@mkdir -p $(BIN)
	@echo ">> [release] $(BIN)/saopanel"
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel ./cmd/saopanel
	@echo ">> [release] $(BIN)/saopanel-agent"
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel-agent ./cmd/agent
	@echo ">> built:"
	@ls -lh $(BIN)/saopanel $(BIN)/saopanel-agent | awk '{printf "   %-28s %s\n", $$9, $$5}'

## build-dev: same binaries with the `dev` build tag (-dev available)
build-dev:
	@mkdir -p $(BIN)
	@echo ">> [dev] $(BIN)/saopanel (-tags $(GOTAGS_DEV))"
	CGO_ENABLED=0 $(GO) build -tags $(GOTAGS_DEV) -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel ./cmd/saopanel
	@echo ">> [dev] $(BIN)/saopanel-agent"
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel-agent ./cmd/agent
	@ls -lh $(BIN)/saopanel $(BIN)/saopanel-agent | awk '{printf "   %-28s %s\n", $$9, $$5}'

## test: unit tests
test:
	$(GO) test ./... -count=1

## vet: static checks
vet:
	$(GO) vet ./...

## fmt: gofmt in place
fmt:
	gofmt -l -w .

## tidy: sync go.mod / go.sum
tidy:
	$(GO) mod tidy

## lint-arch: enforce import boundaries (01 §2.4); must be 0 violations
lint-arch:
	$(GO) run ./internal/tools/lintarch

## clean: remove build output
clean:
	rm -rf $(BIN)

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'
