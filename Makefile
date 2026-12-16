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
DIST     ?= dist
UNIT_DIR := deploy/systemd

.PHONY: all build build-dev web ci verify-clean verify-version test vet fmt tidy lint-arch lint-web mem release mirror units units-check clean help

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

## ci: clean tree + tests + arch lint + unit drift check + build + version
ci: verify-clean test lint-arch lint-web units-check build verify-version
	@echo "ci: ok"

## mem: 10min RSS curve of a real panel + agent in a 1G/1CPU cgroup (release build)
mem: build
	MEMTEST_DURATION=$(MEMTEST_DURATION) MEMTEST_INTERVAL=$(MEMTEST_INTERVAL) ./scripts/memtest.sh

## release: cross-compiled tar.gz packages + SHA256SUMS (06 §6)
release: $(WEB_DIST)
	VERSION=$(VERSION) COMMIT=$(COMMIT) BUILD_TIME=$(BUILD_TIME) DIST=$(DIST) ./scripts/release.sh

## mirror: build dist/mirror/ (install.sh + stable/ packages) for HTTPS hosting
mirror:
	VERSION=$(VERSION) DIST=$(DIST) ./scripts/mirror.sh

## units: regenerate deploy/systemd/*.service from install.sh
units:
	./scripts/gen-units.sh $(UNIT_DIR)

## units-check: the committed units must match install.sh (drift guard)
units-check:
	@tmp=$$(mktemp -d); bad=0; \
	if grep -HnE '^ReadWritePaths=.*(deploy|\.service)' $(UNIT_DIR)/*.service; then \
		echo "units-check: units must not grant write access to deploy/ or a .service file"; bad=1; \
	fi; \
	if grep -nE '^ReadWritePaths=.*/etc/systemd/system' $(UNIT_DIR)/saopanel.service $(UNIT_DIR)/saopanel-tiny.service; then \
		echo "units-check: the panel must not write units; /etc/systemd/system belongs to the agent (M2-A2)"; bad=1; \
	fi; \
	if grep -nE 'systemctl (stop|restart|disable)[^|]*saopanel[*]' deploy/install.sh scripts/*.sh; then \
		echo "units-check: never glob-stop saopanel units, list them one by one"; bad=1; \
	fi; \
	# P9-4: the agent terminal is a full root shell, so the agent unit must not \
	# keep the host read-only (ProtectSystem=strict / ProtectHome=read-only). \
	for f in $(UNIT_DIR)/saopanel-agent.service $(UNIT_DIR)/saopanel-agent-tiny.service; do \
		if ! grep -qE '^ProtectSystem=(no|false)$$' "$$f"; then \
			echo "units-check: $$f must not sandbox the root terminal (ProtectSystem=no)"; bad=1; \
		fi; \
		if ! grep -qE '^ProtectHome=(no|false)$$' "$$f"; then \
			echo "units-check: $$f must not make /root read-only (ProtectHome=no)"; bad=1; \
		fi; \
	done; \
	# L-2: the root shell is a child in the agent cgroup, so the agent unit must \
	# not cap memory or task count; the panel keeps its own ceilings. \
	for f in $(UNIT_DIR)/saopanel-agent.service $(UNIT_DIR)/saopanel-agent-tiny.service; do \
		if grep -qE '^(MemoryHigh|MemoryMax|TasksMax)=' "$$f"; then \
			echo "units-check: $$f must not cap the root shell (no MemoryHigh/MemoryMax/TasksMax)"; bad=1; \
		fi; \
	done; \
	for f in $(UNIT_DIR)/saopanel.service $(UNIT_DIR)/saopanel-tiny.service; do \
		for k in MemoryHigh MemoryMax TasksMax; do \
			grep -qE "^$$k=" "$$f" || { echo "units-check: $$f must keep $$k"; bad=1; }; \
		done; \
	done; \
	for n in /etc/nginx; do \
		if grep -hE '^ReadWritePaths=' $(UNIT_DIR)/saopanel.service $(UNIT_DIR)/saopanel-tiny.service | grep -qE '(^|[[:space:]])-?'"$$n"'([[:space:]]|$$)'; then \
			echo "units-check: the panel must not write $$n (site includes belong to the agent)"; bad=1; \
		fi; \
	done; \
	./scripts/gen-units.sh "$$tmp" >/dev/null; \
	for f in $(UNIT_DIR)/*.service; do \
		b=$$(basename "$$f"); \
		if ! cmp -s "$$f" "$$tmp/$$b"; then \
			echo "units-check: $$f differs from install.sh"; \
			diff -u "$$f" "$$tmp/$$b" || true; bad=1; \
		fi; \
	done; \
	for f in "$$tmp"/*.service; do \
		b=$$(basename "$$f"); \
		[ -f "$(UNIT_DIR)/$$b" ] || { echo "units-check: $(UNIT_DIR)/$$b is missing"; bad=1; }; \
	done; \
	rm -rf "$$tmp"; \
	if [ "$$bad" -ne 0 ]; then echo "units-check: deploy/systemd is stale, run 'make units'"; exit 1; fi; \
	echo "units-check: units match install.sh"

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

## lint-web: one component library, one rhythm (05 §M0-6e); needs node
lint-web:
	@command -v node >/dev/null || { echo "lint-web: node not found (needed to read web/src)"; exit 1; }
	node web/scripts/lint-web.mjs

## lint-manifest: the shipped app manifests must load in the panel's own reader
## (needs a saopanel-apps checkout; release.sh runs the same check before packing)
lint-manifest:
	$(GO) run ./internal/tools/manifestcheck "$${APPS_MANIFEST_DIR:-../saopanel-apps/dist/apps}"

## clean: remove build output
clean:
	rm -rf $(BIN)

## help: list targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'
