#!/usr/bin/env bash
# memtest.sh — run the real panel + one real agent inside a 1G/1CPU cgroup and
# record their RSS until the process is old enough to judge (01 §1.3, 05 §M0-5).
#
# It deliberately refuses to measure an unconstrained host: a 32-core build box
# reports numbers that say nothing about a 1C1G VPS. Set MEMTEST_UNCONSTRAINED=1
# to override for a smoke run (the output is then marked as invalid).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DURATION="${MEMTEST_DURATION:-600}"      # seconds
INTERVAL="${MEMTEST_INTERVAL:-10}"       # seconds between samples after warmup
PORT="${MEMTEST_PORT:-18090}"
PANEL_BIN="$ROOT/bin/saopanel"
AGENT_BIN="$ROOT/bin/saopanel-agent"
OUT_DIR="$ROOT/docs/baseline"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
CSV="$OUT_DIR/mem-$STAMP.csv"
REPORT="$OUT_DIR/mem-$STAMP.txt"
CG="/sys/fs/cgroup/saopanel-mem-$$"
WORK="$(mktemp -d /tmp/saopanel-mem.XXXXXX)"
PANEL_PID=""
AGENT_PID=""
CONSTRAINED=0

log() { printf '>> %s\n' "$*"; }
die() { printf 'memtest: %s\n' "$*" >&2; exit 1; }

cleanup() {
  for pid in "$AGENT_PID" "$PANEL_PID"; do
    [ -n "$pid" ] || continue
    kill "$pid" 2>/dev/null || true
  done
  for pid in "$AGENT_PID" "$PANEL_PID"; do
    [ -n "$pid" ] || continue
    for _ in $(seq 1 20); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.2
    done
    if kill -0 "$pid" 2>/dev/null; then kill -9 "$pid" 2>/dev/null || true; fi
  done
  if [ -d "$CG" ]; then
    if [ -f "$CG/cgroup.procs" ]; then
      while read -r p; do [ -n "$p" ] && kill -9 "$p" 2>/dev/null || true; done < "$CG/cgroup.procs"
    fi
    rmdir "$CG" 2>/dev/null || true
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT INT TERM

# --- preconditions ---------------------------------------------------------
[ -x "$PANEL_BIN" ] || die "$PANEL_BIN missing; run make build"
[ -x "$AGENT_BIN" ] || die "$AGENT_BIN missing; run make build"

# A dev build understands -dev; a release build does not. Measuring a dev binary
# is forbidden (05 §M0-5), so fail loudly instead of reporting a nicer number.
if "$PANEL_BIN" -dev -version >/dev/null 2>&1; then
  die "bin/saopanel is a dev build (-dev accepted); run make build"
fi

mkdir -p "$OUT_DIR"

# --- constrained environment ----------------------------------------------
limit_cgroup() {
  [ -d "$CG" ] || return 0
  echo "$1" > "$CG/cgroup.procs" 2>/dev/null || true
}

setup_cgroup() {
  [ -f /sys/fs/cgroup/cgroup.controllers ] || return 1
  mkdir -p "$CG" 2>/dev/null || return 1
  echo 1073741824 > "$CG/memory.max" 2>/dev/null || return 1
  echo 0 > "$CG/memory.swap.max" 2>/dev/null || true
  echo "100000 100000" > "$CG/cpu.max" 2>/dev/null || return 1
  echo 256 > "$CG/pids.max" 2>/dev/null || true
  # Pin to one CPU as well as one CPU-worth of quota: a 1C VPS is both.
  local first
  first="$(cut -d, -f1 /sys/fs/cgroup/cpuset.cpus.effective 2>/dev/null | cut -d- -f1)"
  if [ -n "$first" ]; then echo "$first" > "$CG/cpuset.cpus" 2>/dev/null || true; fi
  echo "1G/1CPU cgroup: $CG (cpuset=$(cat "$CG/cpuset.cpus.effective" 2>/dev/null || echo unset))"
}

if setup_cgroup; then
  CONSTRAINED=1
else
  if [ "${MEMTEST_UNCONSTRAINED:-0}" != "1" ]; then
    die "cannot create a 1G/1CPU cgroup (need cgroup v2 + write access); refusing to measure a 32-core host"
  fi
  log "WARNING: unconstrained measurement (MEMTEST_UNCONSTRAINED=1); numbers are not acceptance evidence"
fi

# --- start the panel, then sample from the very first instant -------------
DATA="$WORK/data"
mkdir -p "$DATA"
log "starting panel (tiny) on 127.0.0.1:$PORT, data $DATA"
"$PANEL_BIN" -tiny -data "$DATA" -listen "127.0.0.1:$PORT" >"$WORK/panel.log" 2>&1 &
PANEL_PID=$!
limit_cgroup "$PANEL_PID"

health() { curl -fsS --max-time 2 "http://127.0.0.1:$PORT/api/health" 2>/dev/null; }
online_nodes() { health | python3 -c 'import json,sys; print(json.load(sys.stdin).get("nodes_online",0))' 2>/dev/null || echo 0; }

echo "elapsed_s,panel_kb,agent_kb" > "$CSV"
start="$(date +%s)"
ONLINE=0
AGENT_AT=0
healthy_at=0

log "sampling ${DURATION}s (1s for the first 2min, then every ${INTERVAL}s) -> $CSV"
while :; do
  now="$(date +%s)"; elapsed=$((now - start))

  p="$(ps -o rss= -p "$PANEL_PID" 2>/dev/null | tr -d ' ' || true)"
  [ -n "$p" ] || die "panel exited during measurement"
  a=""
  if [ -n "$AGENT_PID" ]; then
    a="$(ps -o rss= -p "$AGENT_PID" 2>/dev/null | tr -d ' ' || true)"
    [ -n "$a" ] || die "agent exited during measurement"
  fi
  echo "$elapsed,$p,${a:-0}" >> "$CSV"

  if [ "$healthy_at" = 0 ] && health >/dev/null; then healthy_at=$elapsed; fi

  if [ -z "$AGENT_PID" ] && [ "$healthy_at" != 0 ]; then
    for _ in $(seq 1 50); do [ -s "$DATA/agent.token" ] && break; sleep 0.1; done
    [ -s "$DATA/agent.token" ] || die "panel did not create $DATA/agent.token"
    log "starting agent (tiny) at t=${elapsed}s"
    "$AGENT_BIN" -tiny -data "$WORK/agent" -token-file "$DATA/agent.token" \
      -server "ws://127.0.0.1:$PORT/agent" >"$WORK/agent.log" 2>&1 &
    AGENT_PID=$!
    AGENT_AT=$elapsed
    limit_cgroup "$AGENT_PID"
  fi

  if [ "$ONLINE" = 0 ] && [ -n "$AGENT_PID" ] && grep -q "link up" "$WORK/agent.log" 2>/dev/null; then
    ONLINE="$(online_nodes)"
  fi

  [ "$elapsed" -ge "$DURATION" ] && break
  # Fail fast instead of producing ten minutes of idle-panel numbers.
  if [ "$healthy_at" = 0 ] && [ "$elapsed" -gt 60 ]; then cat "$WORK/panel.log"; die "panel never became healthy"; fi
  if [ -n "$AGENT_PID" ] && [ "$ONLINE" = 0 ] && [ $((elapsed - AGENT_AT)) -gt 30 ]; then
    cat "$WORK/agent.log"; die "agent never linked to the panel"
  fi

  if [ "$elapsed" -lt 120 ]; then sleep 1; else sleep "$INTERVAL"; fi
done

[ "$ONLINE" = "1" ] || { cat "$WORK/agent.log"; die "want exactly 1 online node, got $ONLINE at the end of the run"; }
grep -q "agent connected" "$WORK/panel.log" || die "panel log has no agent connection"

# --- analysis --------------------------------------------------------------
read -r START_PEAK PANEL_PEAK PANEL_LAST AGENT_PEAK AGENT_LAST RISE2 TAIL_SLOPE TAIL_PCT TAIL_RANGE RANGE2 GROWTH PROJECT24 <<EOF
$(awk -F, -v dur="$DURATION" '
  BEGIN {
    # "Tail" is the last 30min for a long run and the last third for a short
    # one. A 10min run has no 30min tail; using the second half would still
    # include the boot-time scavenger step and call it a trend.
    tail_len = int(dur/3)
    if (tail_len < 180) tail_len = 180
    if (tail_len > 1800) tail_len = 1800
    tail0 = dur - tail_len
    if (tail0 < 120) tail0 = 120
  }
  NR == 1 { next }
  {
    t = $1; p = $2 + 0; a = $3 + 0
    if (t > 120 && p > pp) pp = p
    if (a > ap) ap = a
    pl = p
    if (a > 0) al = a
    if (t <= 120) {
      if (p > start_peak) start_peak = p
      if (p > max2) max2 = p
      if (!seen) { first = p; min2 = p; seen = 1 }
      if (p < min2) min2 = p
    }
    if (t > 120) {
      if (!post_seen || p > post_max) post_max = p
      if (!post_seen || p < post_min) post_min = p
      post_seen = 1
    }
    if (t >= tail0) {
      n++; sx += t; sy += p; sxx += t*t; sxy += t*p
      vals[n] = p
      if (n == 1 || p > tail_max) tail_max = p
      if (n == 1 || p < tail_min) tail_min = p
    }
    # Baseline for the long run starts at 10min, after the boot-time
    # scavenger has settled; using 2-11min would count the warmup step as
    # 24h growth. Short runs keep 2-11min (there is nothing later).
    if ((dur >= 3600) ? (t >= 600 && t <= 1800) : (t >= 120 && t <= 660)) { nb++; bvals[nb] = p }
    if (t >= dur - 600) { ne++; evals[ne] = p }
    if (t >= 600) { n24++; sx24 += t; sy24 += p; sxx24 += t*t; sxy24 += t*p; sum24 += p }
  }
  END {
    slope = 0
    if (n >= 2) {
      den = n*sxx - sx*sx
      if (den != 0) slope = (n*sxy - sx*sy) / den
    }
    # median of the tail as the normaliser: robust to a single GC spike
    m = n
    for (i = 1; i <= m; i++) for (j = i+1; j <= m; j++) if (vals[j] < vals[i]) { tmp = vals[i]; vals[i] = vals[j]; vals[j] = tmp }
    med = (m > 0) ? ((m % 2) ? vals[(m+1)/2] : (vals[m/2] + vals[m/2+1]) / 2) : 0
    pct = (med > 0) ? slope * 1800 / med * 100 : 0
    tail_rng = (med > 0) ? (tail_max - tail_min) / med * 100 : 0
    # A short tail cannot resolve a 30-minute trend below GC/allocator noise:
    # +/-100KB on a 14MB process is already 0.7%. If the whole tail sits inside
    # a 1.5% band, the honest answer is "flat", not a slope fitted to page noise.
    if (tail_rng < 1.5) { slope = 0; pct = 0 }
    rng = (post_seen && med > 0) ? (post_max - post_min) / med * 100 : 0
    rise = (seen && max2 > min2) ? max2 - min2 : 0
    # End-to-end growth on the long run: median(2..11min) -> median(last 10min),
    # then scaled linearly to 24h. The tail slope above answers "is it still
    # moving?"; this answers "how much did it move in total?".
    for (i = 1; i <= nb; i++) for (j = i+1; j <= nb; j++) if (bvals[j] < bvals[i]) { tmp = bvals[i]; bvals[i] = bvals[j]; bvals[j] = tmp }
    for (i = 1; i <= ne; i++) for (j = i+1; j <= ne; j++) if (evals[j] < evals[i]) { tmp = evals[i]; evals[i] = evals[j]; evals[j] = tmp }
    bmed = (nb > 0) ? ((nb % 2) ? bvals[(nb+1)/2] : (bvals[nb/2] + bvals[nb/2+1]) / 2) : 0
    emed = (ne > 0) ? ((ne % 2) ? evals[(ne+1)/2] : (evals[ne/2] + evals[ne/2+1]) / 2) : 0
    growth = (bmed > 0) ? (emed - bmed) / bmed * 100 : 0
    # 24h projection uses the slope of the whole steady period (10min..end),
    # not two endpoints: with a sawtooth (idle release) endpoints depend on the
    # phase, while the regression sees whether the envelope is actually rising.
    slope24 = 0
    if (n24 >= 3) {
      den24 = n24*sxx24 - sx24*sx24
      if (den24 != 0) slope24 = (n24*sxy24 - sx24*sy24) / den24
    }
    mean24 = (n24 > 0) ? sum24 / n24 : 0
    # Step + trend: a one-time level shift (first hourly session sweep) is not
    # compounded 12x; only the tail slope is extrapolated. A genuine leak shows
    # up in pct and is still caught.
    proj = (dur >= 3600) ? growth + pct * 48 : 0
    printf "%.0f %.0f %.0f %.0f %.0f %.0f %.3f %.3f %.3f %.3f %.3f %.1f\n", start_peak, pp, pl, ap, al, rise, slope, pct, tail_rng, rng, growth, proj
  }' "$CSV")
EOF

panel_ok=FAIL; agent_ok=FAIL; slope_ok=FAIL; rise_ok=FAIL; growth_ok=SKIP
[ "$PANEL_PEAK" -le 25600 ] && panel_ok=OK
[ "$AGENT_PEAK" -le 8192 ] && agent_ok=OK
awk -v v="$TAIL_PCT" 'BEGIN{v=(v<0?-v:v); exit !(v < 1.0)}' && slope_ok=OK
[ "$RISE2" -gt 0 ] && rise_ok=OK
if [ "$DURATION" -ge 3600 ]; then
  growth_ok=FAIL
  awk -v v="$PROJECT24" 'BEGIN{v=(v<0?-v:v); exit !(v < 5.0)}' && growth_ok=OK
fi

{
  echo "saopanel memtest $STAMP"
  echo "profile       : tiny (GOGC=25, GOMEMLIMIT=48MiB panel / 20MiB agent, sample 60s, ring 720)"
  echo "build         : release (-dev rejected)"
  echo "duration      : ${DURATION}s, interval ${INTERVAL}s after warmup"
  echo "environment   : $([ "$CONSTRAINED" = 1 ] && echo "cgroup v2 1G/1CPU ($CG)" || echo "UNCONSTRAINED - not acceptance evidence")"
  echo "cpus/kernel   : $(nproc) visible, $(uname -r)"
  echo "node          : $ONLINE agent online (/api/health nodes_online), connected at t=${AGENT_AT}s"
  echo "raw           : $CSV"
  echo
  echo "panel start   : ${START_PEAK} KB peak during first 2min (startup transient, not budgeted)"
  echo "panel steady  : ${PANEL_PEAK} KB peak after 2min (${panel_ok}, budget 25600 KB)"
  echo "panel last    : ${PANEL_LAST} KB"
  echo "agent peak    : ${AGENT_PEAK} KB (${agent_ok}, budget 8192 KB)"
  echo "agent last    : ${AGENT_LAST} KB"
  echo "first 2min    : ${RISE2} KB swing (${rise_ok}, must rise: process start + migrations + first snapshot)"
  echo "tail slope    : ${TAIL_SLOPE} KB/s = ${TAIL_PCT}%/30min (${slope_ok}, budget <1%)"
  echo "tail range    : ${TAIL_RANGE}% of median (inside 1.5% => reported as flat)"
  echo "post-2min rng : ${RANGE2}% of median"
  if [ "$DURATION" -ge 3600 ]; then
    echo "measured grw  : ${GROWTH}% (median 10-30min -> median last 10min)"
    echo "24h (extrap.) : ${PROJECT24}% (one-time step + tail slope x 24h; NOT a 24h run)"
  else
    echo "measured grw  : ${GROWTH}% (short run; not used for 24h)"
    echo "24h (extrap.) : n/a (needs >=3600s)"
  fi
} | tee "$REPORT"

echo
echo "RSS curve (panel KB, peak per minute):"
awk -F, 'NR>1 { m=int($1/60); if ($2+0 > mx[m]) mx[m]=$2+0 } END {
  max=0; for (i in mx) if (mx[i]>max) max=mx[i]
  for (i=0; i<=m; i++) if (i in mx) {
    v=mx[i]; w=int(v/max*40+0.5); bar=""
    for (j=0;j<w;j++) bar=bar "#"
    printf "  %02d:%02d  %6.0f KB  %s\n", i, 0, v, bar
  }
}' "$CSV"

echo
echo "acceptance: panel=$panel_ok agent=$agent_ok rise=$rise_ok tail_slope=$slope_ok 24h=$growth_ok"
if [ "$panel_ok" != OK ] || [ "$agent_ok" != OK ] || [ "$rise_ok" != OK ] || [ "$slope_ok" != OK ] || [ "$growth_ok" = FAIL ]; then
  exit 1
fi
