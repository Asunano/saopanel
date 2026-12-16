#!/usr/bin/env bash
#
# P4e acceptance (post-P7-2): run the formal image under a 1C1G budget, exercise
# the full P4 smoke against it, and keep the resource evidence. site.source and
# its two-state rollback were removed in P7-2, so the legacy site surface is
# asserted as retired instead of switched.
#
#   ./scripts/accept-p4-rollback.sh          # 1C1G container + smoke + perf
#   KEEP=1 ./scripts/accept-p4-rollback.sh   # keep container and volume
#   PERF_REQS=0 ./scripts/accept-p4-rollback.sh   # skip the latency probe
#
# What it does, in order:
#   1. Requires the image (default saopanel:formal, the one deploy/Dockerfile
#      builds). A missing image is reported and the run stops: this script
#      never builds, because the point is the artifact an operator deploys.
#   2. Starts (or reuses) one container with --cpus/--memory as the low-end
#      budget, waits for /healthz, and asserts the etc/agent layout the smoke
#      asserts when it owns the container (1770 root:saopanel).
#   3. Runs scripts/accept-p4.sh against that container. The smoke runs in
#      external mode, so its container-owned steps (layout, sqlite source file)
#      are handled here or by the smoke's docker exec path.
#   4. Samples RSS/CPU, the cgroup memory peak and the OOM counters, then an
#      optional concurrent read probe (PERF_REQS/PERF_CONC).
#   5. the legacy site surface is gone, not gated: /api/site/sites answers a
#      plain 404 (GET and POST) while /api/v1/sites stays live. There is no
#      site.source key left to switch, so no config is written or restored.
#   6. Cleans up the container and volume unless KEEP=1. The run's evidence is
#      the printed table, not the container.
#
# Environment:
#   IMAGE       image to run (default saopanel:formal)
#   CONTAINER   container name (default p4e-perf)
#   VOLUME      data volume (default p4e-perf-root)
#   HOST_PORT   host port mapped to the panel's 8080 (default 18081)
#   BASE_URL    panel URL when the container is not created here (default
#               http://127.0.0.1:$HOST_PORT)
#   CPUS        --cpus (default 1)
#   MEM         --memory (default 192m; tight on purpose for the 1C1G drill)
#   ADMIN_USER  administrator name (default admin)
#   ADMIN_PASS  administrator password. Default: random per run; a rerun
#               against a kept volume must pass the same password.
#   RUN_SMOKE   1 to run scripts/accept-p4.sh (default 1)
#   PERF_REQS   read requests in the latency probe (default 240, below the
#               300 req/min per-IP limiter; 0 disables)
#   PERF_CONC   probe concurrency (default 8)
#   WAIT_SECS   readiness budget per restart (default 180)
#   KEEP=1      keep the container and volume after the run
#
# Requires: docker, curl, python3.
#
# Notes read from the code before writing this:
#   * P7-2 deleted internal/api/site_source.go and config site.source; the old
#     /api/site mount has no handler, so the /api JSON 404 is the whole answer.
#   * config.Load still rejects unknown keys (KnownFields): a config that still
#     carries site.source now fails startup instead of silently selecting an
#     owner.
#
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

IMAGE=${IMAGE:-saopanel:formal}
CONTAINER=${CONTAINER:-p4e-perf}
VOLUME=${VOLUME:-p4e-perf-root}
HOST_PORT=${HOST_PORT:-18081}
BASE_URL=${BASE_URL:-http://127.0.0.1:$HOST_PORT}
CPUS=${CPUS:-1}
MEM=${MEM:-192m}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-}
RUN_SMOKE=${RUN_SMOKE:-1}
PERF_REQS=${PERF_REQS:-240}
PERF_CONC=${PERF_CONC:-8}
WAIT_SECS=${WAIT_SECS:-180}
KEEP=${KEEP:-0}

OWNER_LABEL=saopanel.p4e.rollback=1
CREATED=0
FAILS=0
SKIPS=0
STEP=0

TMP=$(mktemp -d "${TMPDIR:-/tmp}/accept-p4e.XXXXXX") || exit 1
JAR=$TMP/cookies.txt
HDR=$TMP/headers.txt
BODY=$TMP/body.json
RESULTS=$TMP/results.md
mkdir -p "$TMP"
: >"$JAR"
printf '| # | step | expected | actual | verdict | evidence |\n|---:|---|---|---|---|---|\n' >"$RESULTS"

say() { printf '%s\n' "$*"; }
hr() { printf '%s\n' '---------------------------------------------------------------------------'; }

record() { # step expected actual verdict evidence
	STEP=$((STEP + 1))
	local verdict=$4
	local step=${1//|/\\|}
	local expected=${2//|/\\|}
	local actual=${3//|/\\|}
	local evidence=${5//|/\\|}
	printf '| %d | %s | %s | %s | %s | %s |\n' \
		"$STEP" "$step" "$expected" "$actual" "$verdict" "$evidence" >>"$RESULTS"
	case "$verdict" in
	FAIL) FAILS=$((FAILS + 1)) ;;
	SKIP) SKIPS=$((SKIPS + 1)) ;;
	esac
	say "$(printf '%-18s %-34s expect=%-4s got=%-4s %s' "[$verdict]" "$1" "$2" "$3" "$5")"
}
pass() { record "$1" "$2" "$3" PASS "$4"; }
fail() { record "$1" "$2" "$3" FAIL "$4"; }
skip() { record "$1" "$2" "$3" SKIP "$4"; }

cleanup() {
	local rc=$?
	if [ "$CREATED" = 1 ] && [ "$KEEP" != 1 ]; then
		# Container logs are evidence, not state: keep the last lines before
		# the container goes away so the table can be read without rerunning.
		docker logs --tail 15 "$CONTAINER" >"$TMP/container.log" 2>&1 || true
		docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
		docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	fi
	if [ "$KEEP" = 1 ]; then
		say "kept container=$CONTAINER volume=$VOLUME (docker logs -f $CONTAINER)"
	fi
	if [ -n "${KEEP_TMP:-}" ]; then
		say "kept temp dir: $TMP"
	else
		rm -rf "$TMP"
	fi
	exit "$rc"
}
trap cleanup EXIT INT TERM

body_preview() {
	local n=${1:-260}
	tr -d '\r\n' <"$BODY" | cut -c1-"$n"
}

cookie_value() {
	awk -v n="$1" 'BEGIN{FS="\t"} $6==n {v=$7} END{if (v != "") print v}' "$JAR"
}

jget() { # file json-path
	python3 - "$1" "$2" <<'PY'
import json, re, sys
try:
    doc = json.load(open(sys.argv[1]))
except Exception:
    print(""); raise SystemExit(0)
cur = doc
for key in sys.argv[2].split("."):
    if key == "":
        continue
    m = re.match(r"^([^\[]+)(?:\[(\d+)\])?$", key)
    if not m:
        print(""); raise SystemExit(0)
    name, idx = m.group(1), m.group(2)
    cur = cur.get(name) if isinstance(cur, dict) else None
    if idx is not None:
        cur = cur[int(idx)] if isinstance(cur, list) and int(idx) < len(cur) else None
    if cur is None:
        print(""); raise SystemExit(0)
if isinstance(cur, bool):
    print("true" if cur else "false")
elif isinstance(cur, (dict, list)):
    print(json.dumps(cur, separators=(",", ":"), ensure_ascii=False))
else:
    print(cur)
PY
}

req() { # METHOD PATH [JSON_BODY]
	local method=$1 path=$2 data=${3-}
	local args=(-sS --max-time 45 -X "$method" -b "$JAR" -c "$JAR"
		-D "$HDR" -o "$BODY" -w '%{http_code}')
	if [ -n "$data" ]; then
		args+=( -H 'Content-Type: application/json' --data-binary "$data" )
	fi
	if [ "$method" != GET ] && [ "$method" != HEAD ]; then
		local csrf
		csrf=$(cookie_value saopanel_csrf)
		[ -n "$csrf" ] && args+=( -H "X-CSRF-Token: $csrf" )
	fi
	curl "${args[@]}" "$BASE_URL$path"
}

# restart_and_wait measures the cold start: the panel's readiness after a
# restart is part of the low-end budget.
restart_and_wait() {
	local t0 t1 code i=0
	t0=$(date +%s%3N)
	docker restart "$CONTAINER" >/dev/null 2>&1 || { RESTART_SECS="?"; return 1; }
	while [ "$i" -lt "$WAIT_SECS" ]; do
		code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 "$BASE_URL/healthz" 2>/dev/null || true)
		[ "$code" = 200 ] && break
		sleep 1
		i=$((i + 1))
	done
	t1=$(date +%s%3N)
	RESTART_SECS=$((t1 - t0))
	[ "$code" = 200 ]
}

login() {
	local setup csrf code
	: >"$JAR"
	code=$(req GET /api/auth/session)
	setup=$(jget "$BODY" setup_required)
	if [ "$setup" = true ]; then
		[ -n "$ADMIN_PASS" ] || {
			ADMIN_PASS=$(python3 -c 'import secrets,string; a=string.ascii_letters+string.digits; print("".join(secrets.choice(a) for _ in range(24)))')
			say "admin password: (random, generated for this run)"
		}
		local body
		body=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
		code=$(req POST /api/auth/setup "$body")
		[ "$code" = 200 ] || { say "setup failed: $code $(body_preview)"; return 1; }
	fi
	# The login rotates the CSRF cookie, so read it after the session call and
	# re-read it before each unsafe request (req does that).
	csrf=$(cookie_value saopanel_csrf)
	local lb
	lb=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
	code=$(req POST /api/auth/login "$lb")
	[ "$code" = 200 ] || { say "login failed: $code $(body_preview)"; return 1; }
	return 0
}

stats_row() { # label
	docker stats --no-stream --format '{{.CPUPerc}} {{.MemUsage}} {{.MemPerc}} {{.PIDs}}' "$CONTAINER" 2>/dev/null
}

wait_health() {
	local i=0 code
	while [ "$i" -lt "$WAIT_SECS" ]; do
		code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 3 "$BASE_URL/healthz" 2>/dev/null || true)
		[ "$code" = 200 ] && { echo 200; return 0; }
		sleep 2
		i=$((i + 2))
	done
	echo "${code:-none}"
	return 1
}

# --------------------------------------------------------------------------
# 0. Preconditions
# --------------------------------------------------------------------------
command -v docker >/dev/null || { say "docker not found"; exit 2; }
command -v curl >/dev/null || { say "curl not found"; exit 2; }
command -v python3 >/dev/null || { say "python3 not found"; exit 2; }

if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
	say "image $IMAGE is missing: build it with deploy/Dockerfile first (this script never builds)"
	say "  docker build -f deploy/Dockerfile -t $IMAGE ."
	exit 3
fi
image_id=$(docker image inspect "$IMAGE" --format '{{.Id}}' | cut -c1-19)
image_size=$(docker image inspect "$IMAGE" --format '{{.Size}}' | awk '{printf "%.1fMB", $1/1048576}')
say "image: $IMAGE $image_id $image_size"

if docker inspect "$CONTAINER" >/dev/null 2>&1; then
	say "container: reusing $CONTAINER"
	docker start "$CONTAINER" >/dev/null 2>&1 || true
	# Only a container this script started is removed at the end: the label is
	# what distinguishes it from an operator's container that happens to use
	# the same name.
	if [ "$(docker inspect "$CONTAINER" --format '{{index .Config.Labels "saopanel.p4e.rollback"}}' 2>/dev/null)" = 1 ]; then
		CREATED=1
	fi
else
	docker volume create "$VOLUME" >/dev/null || { say "cannot create volume $VOLUME"; exit 2; }
	# ENTRANCE=off is the compose default; a gate with no path is fail-closed.
	docker run -d --name "$CONTAINER" --label "$OWNER_LABEL" --cpus="$CPUS" --memory="$MEM" \
		-p "$HOST_PORT:8080" -e SAOPANEL_ENTRANCE=off \
		-v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null || { say "docker run failed"; exit 2; }
	CREATED=1
fi

limits=$(docker inspect "$CONTAINER" --format '{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}}' 2>/dev/null | \
	awk '{cpus=($1=="0")?"unset":$1/1000000000; mem=($2=="0")?"unset":int($2/1048576)"MiB"; printf "cpus=%s mem=%s", cpus, mem}')
say "limits: $limits"

code=$(wait_health) || { fail "container health" 200 "${code:-none}" "healthz not ready in ${WAIT_SECS}s"; docker logs --tail 25 "$CONTAINER" 2>&1 | tail -25; exit 2; }
pass "container health (1C1G)" 200 200 "limits: $limits"

# The budget has to be the container's own cgroup, not just a CLI flag: read
# the limits back from inside the container the way the panel sees them.
mem_max=$(docker exec "$CONTAINER" sh -c 'cat /sys/fs/cgroup/memory.max 2>/dev/null' 2>/dev/null || true)
cpu_max=$(docker exec "$CONTAINER" sh -c 'cat /sys/fs/cgroup/cpu.max 2>/dev/null' 2>/dev/null || true)
want_mem=$(docker inspect "$CONTAINER" --format '{{.HostConfig.Memory}}' 2>/dev/null)
if [ -n "$mem_max" ] && [ "$mem_max" = "$want_mem" ] && [ -n "$cpu_max" ]; then
	pass "cgroup budget enforced" "memory.max=$want_mem" "memory.max=$mem_max cpu.max=$cpu_max" "limits read inside the container"
else
	fail "cgroup budget enforced" "memory.max=$want_mem" "memory.max=${mem_max:-none} cpu.max=${cpu_max:-none}" "the drill proves nothing unless the container cgroup carries the limit"
fi

# The layout the panel needs: the smoke asserts this only when it owns the
# container, so it is asserted here for the reused/external case too.
layout=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/saopanel/etc/agent 2>/dev/null || true)
token=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/saopanel/etc/agent/api.token 2>/dev/null || true)
if [ "$layout" = "1770 root:saopanel" ]; then
	pass "etc/agent layout" "1770 root:saopanel" "$layout" "api.token ${token:-absent}"
else
	fail "etc/agent layout" "1770 root:saopanel" "${layout:-stat failed}" "the panel must read api.token and write panel_ed25519.pub"
fi

# --------------------------------------------------------------------------
# 1. P4 smoke against this container (24 assertions with the smoke's own
#    container steps; 23 in external mode, where the layout step above is the
#    missing one and is asserted by this script instead).
# --------------------------------------------------------------------------
if [ -z "$ADMIN_PASS" ]; then
	# The smoke creates the admin on a fresh volume and the rollback logs in
	# with the same password, so it is decided once, before the smoke runs.
	ADMIN_PASS=$(python3 -c 'import secrets,string; a=string.ascii_letters+string.digits; print("".join(secrets.choice(a) for _ in range(24)))')
	say "admin password: (random, generated for this run)"
fi

if [ "$RUN_SMOKE" = 1 ]; then
	smoke_log=$TMP/smoke.log
	BASE_URL="$BASE_URL" CONTAINER="$CONTAINER" VOLUME="$VOLUME" \
		ADMIN_USER="$ADMIN_USER" ADMIN_PASS="$ADMIN_PASS" KEEP=1 \
		bash scripts/accept-p4.sh >"$smoke_log" 2>&1
	smoke_rc=$?
	smoke_pass=$(grep -c '| PASS |' "$smoke_log" || true)
	smoke_skip=$(grep -c '| SKIP |' "$smoke_log" || true)
	smoke_fail=$(grep -c '| FAIL |' "$smoke_log" || true)
	if [ "$smoke_rc" = 0 ] && [ "$smoke_fail" = 0 ]; then
		pass "scripts/accept-p4.sh" "24 PASS" "$smoke_pass PASS" "skips=$smoke_skip fails=$smoke_fail (layout asserted above: 1 extra)"
	else
		fail "scripts/accept-p4.sh" "24 PASS" "$smoke_pass PASS" "skips=$smoke_skip fails=$smoke_fail; rc=$smoke_rc"
		grep -E '\[FAIL\]' "$smoke_log" | head -10 | sed 's/^/    /'
	fi
else
	skip "scripts/accept-p4.sh" "24 PASS" "RUN_SMOKE=0" "smoke not requested"
fi


# --------------------------------------------------------------------------
# 2. Low-end budget: RSS/CPU, cgroup peak, OOM counters, latency probe
# --------------------------------------------------------------------------
hr
say "1C1G budget: $limits"
say "stats after smoke: $(stats_row | tr '\t' ' ')"
peak_bytes=$(docker exec "$CONTAINER" sh -c 'cat /sys/fs/cgroup/memory.peak 2>/dev/null || echo 0' 2>/dev/null || echo 0)
peak_mib=$((peak_bytes / 1048576))
events=$(docker exec "$CONTAINER" sh -c 'cat /sys/fs/cgroup/memory.events 2>/dev/null | tr "\n" " "' 2>/dev/null || true)
say "cgroup memory.peak: ${peak_mib}MiB (bytes=$peak_bytes, includes page cache); events: ${events:-unavailable}"
oom_kill=$(printf '%s' "$events" | awk '/oom_kill /{print $2}')
if [ -n "$oom_kill" ]; then
	[ "$oom_kill" = 0 ] \
		&& pass "no OOM kill" 0 "$oom_kill" "peak=${peak_mib}MiB mem=$MEM events=$events" \
		|| fail "no OOM kill" 0 "$oom_kill" "peak=${peak_mib}MiB mem=$MEM events=$events"
else
	skip "no OOM kill" 0 "memory.events unreadable" "peak=${peak_mib}MiB"
fi

if [ "$PERF_REQS" -gt 0 ]; then
	if restart_and_wait; then
		pass "cold start (restart -> healthz)" "<${WAIT_SECS}s" "${RESTART_SECS}ms" "restart with the smoke's data in place"
	else
		fail "cold start (restart -> healthz)" "<${WAIT_SECS}s" "not ready" "docker logs:"
		docker logs --tail 25 "$CONTAINER" 2>&1 | tail -25 | sed 's/^/    /'
	fi
	login || fail "login for the probe" 200 "failed" "$(body_preview)"
	python3 - "$BASE_URL" "$JAR" "$PERF_REQS" "$PERF_CONC" <<'PY' >"$TMP/perf.txt" 2>&1
import http.cookiejar, statistics, sys, time, urllib.request
from concurrent.futures import ThreadPoolExecutor
base, jar, n, conc = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
cj = http.cookiejar.MozillaCookieJar(jar)
cj.load(ignore_discard=True, ignore_expires=True)
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
paths = ["/api/v1/sites", "/api/v1/apps", "/api/v1/cron/tasks", "/api/v1/jobs?limit=1", "/healthz"]
def one(i):
    t0 = time.perf_counter()
    try:
        with op.open(base + paths[i % len(paths)], timeout=20) as r:
            r.read(); code = r.status
    except Exception as e:
        code = getattr(e, "code", -1)
    return (time.perf_counter() - t0) * 1000, code
t0 = time.perf_counter()
with ThreadPoolExecutor(max_workers=conc) as ex:
    res = list(ex.map(one, range(n)))
wall = time.perf_counter() - t0
lat = sorted(r[0] for r in res)
codes = {}
for _, c in res:
    codes[c] = codes.get(c, 0) + 1
pct = lambda p: lat[min(len(lat) - 1, int(len(lat) * p))]
print(f"requests={n} concurrency={conc} wall={wall:.2f}s rps={n/wall:.1f}")
print(f"latency_ms p50={statistics.median(lat):.1f} p95={pct(0.95):.1f} p99={pct(0.99):.1f} max={lat[-1]:.1f}")
print("status_codes=" + ",".join(f"{k}:{v}" for k, v in sorted(codes.items())))
PY
	sed 's/^/    /' "$TMP/perf.txt"
	perf_rps=$(sed -n 's/^requests=.*rps=\([0-9.]*\)$/\1/p' "$TMP/perf.txt")
	perf_p95=$(sed -n 's/^latency_ms.*p95=\([0-9.]*\).*/\1/p' "$TMP/perf.txt")
	perf_codes=$(sed -n 's/^status_codes=//p' "$TMP/perf.txt")
	# 429 is the panel's own per-IP limiter (300 req/min,
	# internal/api/ratelimit.go), not a throughput failure: a probe above that
	# budget is expected to see it. Anything else (5xx, timeouts, 401) is a
	# real defect.
	ok200=$(printf '%s' "$perf_codes" | tr ',' '\n' | awk -F: '$1=="200"{print $2}')
	unexpected=$(printf '%s' "$perf_codes" | tr ',' '\n' | awk -F: '$1!="200" && $1!="429"{print}' | tr '\n' ',')
	if [ -n "$perf_rps" ] && [ -z "$unexpected" ] && [ "${ok200:-0}" -gt 0 ]; then
		pass "read probe (1 cpu, $PERF_CONC conc)" "no 5xx/timeouts" "$perf_codes" "${perf_rps} rps p95=${perf_p95}ms (429 = panel limiter 300 req/min/IP)"
	else
		fail "read probe (1 cpu, $PERF_CONC conc)" "no 5xx/timeouts" "${perf_codes:-none}" "${perf_rps:-0} rps p95=${perf_p95:-?}ms unexpected=${unexpected:-none}"
	fi
	say "stats after probe: $(stats_row | tr '\t' ' ')"
else
	skip "read probe" "PERF_REQS>0" "disabled" "PERF_REQS=0"
fi

# --------------------------------------------------------------------------
# 3. legacy site surface: old mount 404, v1 live
# --------------------------------------------------------------------------
hr
if login; then
	code=$(req GET /api/site/sites)
	[ "$code" = 404 ] \
		&& pass "GET /api/site/sites retired" 404 "$code" "$(body_preview 120)" \
		|| fail "GET /api/site/sites retired" 404 "$code" "$(body_preview)"
	code=$(req POST /api/site/sites '{}')
	[ "$code" = 404 ] \
		&& pass "POST /api/site/sites retired" 404 "$code" "$(body_preview 120)" \
		|| fail "POST /api/site/sites retired" 404 "$code" "$(body_preview)"
	code=$(req GET /api/v1/sites)
	[ "$code" = 200 ] \
		&& pass "GET /api/v1/sites (agent)" 200 "$code" "items=$(jget "$BODY" data.items) $(body_preview 110)" \
		|| fail "GET /api/v1/sites (agent)" 200 "$code" "$(body_preview)"
else
	fail "login (retirement check)" 200 "failed" "cannot assert the surfaces without a session"
fi

# --------------------------------------------------------------------------
# 4. Summary
# --------------------------------------------------------------------------
hr
cat "$RESULTS"
hr
if [ "$FAILS" -eq 0 ]; then
	say "P4E PASS (skips=$SKIPS)"
	rc=0
else
	say "P4E FAIL: failures=$FAILS skips=$SKIPS"
	rc=1
fi
if [ -f "$TMP/container.log" ]; then
	say "container logs (tail, container removed):"
	sed 's/^/  /' "$TMP/container.log"
fi
exit "$rc"
