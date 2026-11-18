SHELL := /bin/bash

APP        := saopanel
BIN        := bin
GO         ?= go
VERSION    ?= 0.1.0-dev
# Commit is taken from HEAD, and a dirty tree is marked: a binary built from
# uncommitted code must not claim to be HEAD (05 §M0-3, "先 commit 再 build").
GIT_HEAD   := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
GIT_DIRTY  := $(shell git status --porcelain 2>/dev/null | head -n1)
COMMIT     ?= $(GIT_HEAD)$(if $(GIT_DIRTY),-dirty,)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -s -w \
	-X main.Version=$(VERSION) \
	-X main.Commit=$(COMMIT) \
	-X main.BuildTime=$(BUILD_TIME)

GOTAGS_DEV := dev

# mem target: 600s = the M0-5 acceptance run; use MEMTEST_DURATION=7200 for the
# 2h soak that feeds the 24h extrapolation.
MEMTEST_DURATION ?= 600
MEMTEST_INTERVAL ?= 10

WEB_DIR  := web
WEB_DIST := $(WEB_DIR)/dist/index.html

.PHONY: all build build-dev web ci verify-clean verify-version test vet fmt tidy lint-arch mem clean help

all: build

## web: build the SPA into web/dist (needs pnpm; the output is embedded)
web:
	cd $(WEB_DIR) && pnpm install --frozen-lockfile && pnpm build

# The SPA is embedded, so it must exist before the Go build. It is committed,
# which keeps `make build` working on a machine without Node.
$(WEB_DIST):
	@echo ">> [web] dist missing, building it"
	$(MAKE) web

## build: release binaries (no -dev flag compiled in)
build: $(WEB_DIST)
	@mkdir -p $(BIN)
	@echo ">> [release] $(BIN)/saopanel"
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel ./cmd/saopanel
	@echo ">> [release] $(BIN)/saopanel-agent"
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel-agent ./cmd/agent
	@echo ">> built:"
	@ls -lh $(BIN)/saopanel $(BIN)/saopanel-agent | awk '{printf "   %-28s %s\n", $$9, $$5}'

## build-dev: same binaries with the `dev` build tag (-dev available)
build-dev: $(WEB_DIST)
	@mkdir -p $(BIN)
	@echo ">> [dev] $(BIN)/saopanel (-tags $(GOTAGS_DEV))"
	CGO_ENABLED=0 $(GO) build -tags $(GOTAGS_DEV) -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel ./cmd/saopanel
	@echo ">> [dev] $(BIN)/saopanel-agent"
	CGO_ENABLED=0 $(GO) build -tags $(GOTAGS_DEV) -trimpath -buildvcs=false -ldflags '$(LDFLAGS)' -o $(BIN)/saopanel-agent ./cmd/agent
	@ls -lh $(BIN)/saopanel $(BIN)/saopanel-agent | awk '{printf "   %-28s %s\n", $$9, $$5}'

## verify-clean: fail when the tree is dirty (CI build precondition)
verify-clean:
	@git diff --quiet || { echo "verify-clean: unstaged changes"; git diff --stat; exit 1; }
	@git diff --cached --quiet || { echo "verify-clean: staged but uncommitted"; git diff --cached --stat; exit 1; }
	@test -z "$$(git status --porcelain)" || { echo "verify-clean: untracked files"; git status --porcelain; exit 1; }
	@echo "verify-clean: tree matches HEAD ($(GIT_HEAD))"

## verify-version: the built panel must report exactly HEAD
verify-version:
	@head=$$(git rev-parse --short HEAD); \
	got=$$(./$(BIN)/saopanel -version | sed -n 's/.*commit \([^,]*\),.*/\1/p'); \
	if [ "$$got" != "$$head" ]; then echo "verify-version: binary reports $$got, HEAD is $$head"; exit 1; fi; \
	echo "verify-version: panel commit $$got == HEAD"

## ci: clean tree + tests + arch lint + release build + version assertion
ci: verify-clean test lint-arch build verify-version
	@echo "ci: ok"

## mem: 10min RSS curve of a real panel + agent in a 1G/1CPU cgroup (release build)
mem: build
	MEMTEST_DURATION=$(MEMTEST_DURATION) MEMTEST_INTERVAL=$(MEMTEST_INTERVAL) ./scripts/memtest.sh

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
