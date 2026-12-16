#!/usr/bin/env bash
# HISTORICAL (P7-6, 2026-12): the panel-side /api/jobs queue and the domain
# modules (site, appstore, cron, file, database, redis, system, logs) were
# deleted; their old routes now answer 404 and there is no panel job to poll.
# This file records what was actually run at the time. It must not be re-run
# against a current panel; live acceptance lives in scripts/accept-p6-*.sh.
# NOTE (path-model, 2026-11): this script was written and run against the
# pre-single-root layout (/var/lib/saopanel + /www + /etc/saopanel). Before
# re-running it on a current panel, read docs/design/path-model.md and map:
#   /var/lib/saopanel           -> /opt/saopanel            (the root)
#   /var/lib/saopanel/saopanel.db -> /opt/saopanel/state/saopanel.db
#   /var/lib/saopanel/{site-conf,certs,acme,backups,snapshots,trash}
#                               -> /opt/saopanel/state/...
#   /www                        -> /opt/saopanel/www
#   /var/log/saopanel           -> /opt/saopanel/log
#   /etc/saopanel/config.yaml   -> /opt/saopanel/etc/panel.yaml
#   /usr/share/saopanel/apps    -> /opt/saopanel/share/manifests

# M2-B acceptance: scheduled tasks, the internal backend, and the job log.
#
# Same shape as accept-m2a.sh: it logs in through the real entrance, talks to the
# panel over 127.0.0.1, and prints OK/FAIL lines that the evidence quotes verbatim.
# Every section records before it acts.
set -u

BASE=${BASE:-http://127.0.0.1:21300}
UPW=${UPW:-Accept-26!panel}
JAR=${JAR:-/tmp/panel.jar}
LOG=/root/evidence/accept-m2b.log

log() { printf '%s\n' "$*" | tee -a "$LOG"; }
fail() { log "FAIL $*"; }
ok() { log "OK $*"; }

# One instance at a time: two of these interleaving is how M2-A produced a fake
# "install stopped after two seconds".
exec 9>/run/saopanel-accept-m2b.lock
flock -n 9 || { echo "another acceptance run holds the lock"; exit 1; }

: >"$LOG"
log "### 0. login and prerequisites"
# The panel's only way in is the entrance form: the first run asks for a password
# twice, later runs once. There is no JSON login endpoint, and the gate answers
# 404 to everything else until this succeeds.
P=$(awk '/^[[:space:]]*path:/ {gsub(/["[:space:]]/,"",$2); print $2; exit}' /etc/saopanel/config.yaml)
if ! curl -sS -b "$JAR" "$BASE/api/auth/session" 2>/dev/null | grep -q '"authenticated":true'; then
  PAGE=$(curl -sS -c "$JAR" "$BASE/$P")
  CSRF=$(printf '%s' "$PAGE" | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p')
  if printf '%s' "$PAGE" | grep -q '首次使用'; then
    curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE/$P" \
      --data-urlencode "csrf=$CSRF" --data-urlencode 'next=/' \
      --data-urlencode 'username=admin' --data-urlencode "password=$UPW" --data-urlencode "confirm=$UPW"
  else
    curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE/$P" \
      --data-urlencode "csrf=$CSRF" --data-urlencode 'next=/' \
      --data-urlencode 'username=admin' --data-urlencode "password=$UPW"
  fi
fi
log "login: $(curl -sS -b "$JAR" "$BASE/api/auth/session" | head -c 80)"
log "panel: $(systemctl is-active saopanel) agent: $(systemctl is-active saopanel-agent)"
if command -v cron >/dev/null || command -v crond >/dev/null; then
  log "crond: present ($(command -v cron || command -v crond))"
else
  log "crond: absent on this host"
fi

api() { curl -sS -b "$JAR" -H 'Content-Type: application/json' "$@"; }
# field <json> <key>: pull one top-level scalar without jq.
field() { printf '%s' "$1" | sed -n "s/.*\"$2\":\"\([^\"]*\)\".*/\1/p" | head -1; }

log
log "### 1. the parser refuses a zero step and says which field"
BAD=$(api -X POST "$BASE/api/cron/tasks" -d '{"id":"bad-step","expr":"*/0 * * * *","command":"/bin/true"}')
log "response: $(printf '%s' "$BAD" | head -c 240)"
case "$BAD" in
  *"step must be at least 1"*) ok "*/0 refused with the reason" ;;
  *) fail "*/0 was not refused with a reason" ;;
esac
case "$BAD" in
  *args_invalid*) ok "reported as a bad argument (422)" ;;
  *) fail "not reported as a bad argument" ;;
esac

log
log "### 2. a one-minute task runs twice within two minutes"
RESP=$(api -X POST "$BASE/api/cron/tasks" \
  -d '{"id":"every-minute","name":"every minute","expr":"* * * * *","command":"/bin/echo tick","backend":"internal","overlap":"skip","timeout_sec":30,"enabled":true}')
log "create: $(printf '%s' "$RESP" | head -c 200)"
TASK=$(api "$BASE/api/cron/tasks")
log "next_run: $(printf '%s' "$TASK" | sed -n 's/.*"id":"every-minute"[^}]*"next_run":"\([^"]*\)".*/\1/p' | head -1)"

start=$(date +%s)
done_runs=0
while [ $(( $(date +%s) - start )) -lt 150 ]; do
  H=$(api "$BASE/api/cron/tasks/every-minute/history")
  done_runs=$(printf '%s' "$H" | grep -o '"status":"succeeded"' | wc -l | tr -d ' ')
  if [ "$done_runs" -ge 2 ]; then break; fi
  sleep 5
done
log "succeeded runs in $(( $(date +%s) - start ))s: $done_runs"
[ "$done_runs" -ge 2 ] && ok "the one-minute task ran $done_runs times" || fail "only $done_runs runs"

FIRST_JOB=$(printf '%s' "$H" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -1)
log "latest job: $FIRST_JOB"

log
log "### 3. the job log pages by sequence"
P1=$(api "$BASE/api/jobs/$FIRST_JOB/logs?after_seq=0&limit=1")
log "page1: $(printf '%s' "$P1" | head -c 200)"
P1_LAST=$(printf '%s' "$P1" | sed -n 's/.*"seq":\([0-9]*\).*/\1/p' | tail -1)
P2=$(api "$BASE/api/jobs/$FIRST_JOB/logs?after_seq=${P1_LAST:-0}&limit=1")
P2_FIRST=$(printf '%s' "$P2" | sed -n 's/.*"seq":\([0-9]*\).*/\1/p' | head -1)
log "page1 last seq=$P1_LAST, page2 first seq=$P2_FIRST"
if [ -n "$P2_FIRST" ] && [ "$P2_FIRST" -gt "${P1_LAST:-0}" ]; then
  ok "after_seq pages forward without repeating"
else
  fail "after_seq did not page forward (page2 first=$P2_FIRST, page1 last=$P1_LAST)"
fi

log
log "### 4. a chatty task: cap+10% (5500 lines) leaves a ring, and it says so"
api -X POST "$BASE/api/cron/tasks" \
  -d '{"id":"chatty","name":"chatty","expr":"0 0 1 1 *","command":"/usr/bin/seq 1 5500","backend":"internal","timeout_sec":120,"enabled":true}' >/dev/null
RUN=$(api -X POST "$BASE/api/cron/tasks/chatty/run")
CJOB=$(field "$RUN" id)
log "job: $CJOB"
for i in $(seq 1 60); do
  ST=$(api "$BASE/api/jobs/$CJOB" | sed -n 's/.*"status":"\([^"]*\)".*/\1/p' | head -1)
  case "$ST" in succeeded|failed|canceled|timeout) break ;; esac
  sleep 2
done
log "status: $ST"
META=$(api "$BASE/api/jobs/$CJOB/logs?after_seq=0&limit=3")
log "window: $(printf '%s' "$META" | sed -n 's/.*\("first_seq":[0-9]*,"last_seq":[0-9]*,"log_bytes":[0-9]*,"truncated":[a-z]*\).*/\1/p' | head -1)"
case "$META" in
  *'"truncated":true'*) ok "5500 lines: the job says the log was truncated" ;;
  *) fail "5500 lines and truncated is not true" ;;
esac
FIRST_SEQ=$(printf '%s' "$META" | sed -n 's/.*"first_seq":\([0-9]*\).*/\1/p' | head -1)
# 5500 command lines plus the scope preamble (M2-C) make 5501 rows: dropping
# 501 leaves 5000, so the first retained sequence is 502.
if [ "$FIRST_SEQ" = "502" ]; then
  ok "first_seq is exactly 502 (5000 retained, 501 dropped incl. the scope line)"
else
  fail "first_seq = ${FIRST_SEQ:-?}, want 502"
fi
BYTES=$(printf '%s' "$META" | sed -n 's/.*"log_bytes":\([0-9]*\).*/\1/p' | head -1)
[ -n "$BYTES" ] && [ "$BYTES" -le 1048576 ] && ok "log_bytes $BYTES is inside the 1MiB budget" || fail "log_bytes ${BYTES:-?} is over budget"

log
log "### 5. an overlap is skipped, not stacked"
api -X POST "$BASE/api/cron/tasks" \
  -d '{"id":"sleeper","name":"sleep 90","expr":"* * * * *","command":"/bin/sleep 90","backend":"internal","overlap":"skip","timeout_sec":120,"enabled":true}' >/dev/null
SJOB=$(field "$(api -X POST "$BASE/api/cron/tasks/sleeper/run")" id)
log "first run: $SJOB"
# Wait for the next window: the tick is 30s, so a minute boundary can land up to
# 90s after the run-now. Poll instead of guessing a sleep.
STATUS=""
for i in $(seq 1 30); do
  SL=$(api "$BASE/api/cron/tasks")
  STATUS=$(printf '%s' "$SL" | sed -n 's/.*"id":"sleeper"[^}]*"last_status":"\([^"]*\)".*/\1/p' | head -1)
  case "$STATUS" in skipped_overlap|missed) break ;; esac
  sleep 5
done
log "sleeper last_status: $STATUS"
case "$STATUS" in
  skipped_overlap) ok "the second tick was skipped, not started" ;;
  *) fail "last_status is $STATUS, expected skipped_overlap" ;;
esac
api -X POST "$BASE/api/jobs/$SJOB/cancel" >/dev/null

log
log "### 6. the internal backend does not need crond; the system backend says"
case "$(api "$BASE/api/cron/tasks")" in
  *'"internal":true'*) ok "internal backend is available" ;;
  *) fail "internal backend reports unavailable" ;;
esac
SYSRESP=$(api -X POST "$BASE/api/cron/tasks" \
  -d '{"id":"system-task","name":"system","expr":"*/5 * * * *","command":"/bin/true","backend":"system"}')
log "system create: $(printf '%s' "$SYSRESP" | head -c 200)"
case "$SYSRESP" in
  *cron_unavailable*) ok "system backend answered cron_unavailable with a reason" ;;
  *) fail "system backend did not answer cron_unavailable" ;;
esac

log
log "### 7. a restart keeps the tasks and a sensible next run"
BEFORE=$(api "$BASE/api/cron/tasks/every-minute" 2>/dev/null)
NB=$(printf '%s' "$BEFORE" | sed -n 's/.*"next_run":"\([^"]*\)".*/\1/p' | head -1)
systemctl restart saopanel
sleep 8
for i in $(seq 1 20); do
  api "$BASE/api/cron/tasks" >/dev/null 2>&1 && break
  sleep 1
done
curl -sS -b "$JAR" -c "$JAR" -o /dev/null "$BASE/" || true
AFTER=$(api "$BASE/api/cron/tasks")
NA=$(printf '%s' "$AFTER" | sed -n 's/.*"next_run":"\([^"]*\)".*/\1/p' | head -1)
log "next_run before: $NB"
log "next_run after:  $NA (now: $(date -Is))"
case "$AFTER" in
  *every-minute*) ok "the task survived the restart" ;;
  *) fail "the task is gone after the restart" ;;
esac
if [ -n "$NA" ]; then
  NEXT_EPOCH=$(date -d "$NA" +%s 2>/dev/null || echo 0)
  NOW=$(date +%s)
  DELTA=$(( NEXT_EPOCH - NOW ))
  log "next run in ${DELTA}s"
  if [ "$DELTA" -ge -5 ] && [ "$DELTA" -le 120 ]; then
    ok "next_run is within the next two minutes"
  else
    fail "next_run is ${DELTA}s away, which is not sensible for a one-minute task"
  fi
else
  fail "no next_run after the restart"
fi

log
log "### done $(date)"
