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

# The M2 tail: the three promises that were still open when M2 was called
# "functionally closed, release not closed", checked on a machine where nothing
# but the panel has been installed.
#
#   bash accept-m2-tail.sh                       # defaults: 127.0.0.1:21300
#   BASE=http://127.0.0.1:24683 UPW='...' bash accept-m2-tail.sh
#
# What it proves, and how:
#   1. the tiny unit runs the panel under MemoryHigh=64M, and the kernel agrees
#      (memory.high), with no throttling yet (memory.events high 0);
#   2. a task created without run_as runs as saopanel — checked by job output,
#      not by the column;
#   3. a root task is refused until an approval is minted and its name typed,
#      and only then does it run as uid 0;
#   4. an @reboot task runs once per boot: a panel restart in the same boot is
#      not a second boot, and the run list stays at one.
#
# Every line is a curl, a systemctl, or a read of a file the panel wrote.
set -u

BASE=${BASE:-http://127.0.0.1:21300}
UPW=${UPW:-S1-clean-2026!}
JAR=${JAR:-/tmp/panel-m2.jar}
LOG=${LOG:-/root/evidence/accept-m2-tail.log}

mkdir -p "$(dirname "$LOG")"
: >"$LOG"
FAILS=0
log() { printf '%s\n' "$*" | tee -a "$LOG"; }
ok() { log "OK   $*"; }
fail() { log "FAIL $*"; FAILS=$((FAILS + 1)); }

api() { curl -sS -b "$JAR" -c "$JAR" -H 'Content-Type: application/json' "$@"; }
field() { printf '%s' "$1" | sed -n "s/.*\"$2\":\"\([^\"]*\)\".*/\1/p" | head -1; }
num() { printf '%s' "$1" | sed -n "s/.*\"$2\":\([0-9]*\).*/\1/p" | head -1; }
jobid() { printf '%s' "$1" | grep -o '"job":{[^}]*}' | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -1; }
# one task object out of {"tasks":[...]}, by id
taskjson() {
	printf '%s' "$1" | tr '{' '\n' | grep "\"id\":\"$2\"" | head -1
}

waitjob() {
	local id=$1 limit=${2:-120} waited=0 body state
	while [ "$waited" -lt "$limit" ]; do
		body=$(api "$BASE/api/jobs/$id")
		state=$(field "$body" status)
		case "$state" in
		succeeded | failed | canceled) printf '%s' "$state"; return 0 ;;
		esac
		sleep 2
		waited=$((waited + 2))
	done
	printf 'timeout'
	return 1
}

# joboutput <job id>: the child's stdout, which is how "which uid ran this" is
# answered without trusting the task row. The runner keeps it in the job log
# table (GET /api/jobs/{id}/logs), not in a file the panel can read.
joboutput() {
	api "$BASE/api/jobs/$1/logs" | sed -n 's/.*"line":"\([^"]*\)".*/\1/p'
}

log "### 0. login"
P=$(awk '/^[[:space:]]*path:/ {gsub(/["[:space:]]/,"",$2); print $2; exit}' /etc/saopanel/config.yaml)
if ! api "$BASE/api/auth/session" | grep -q '"authenticated":true'; then
	PAGE=$(curl -sS -c "$JAR" "$BASE/$P")
	CSRF=$(printf '%s' "$PAGE" | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p')
	curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE/$P" \
		--data-urlencode "csrf=$CSRF" --data-urlencode 'next=/' \
		--data-urlencode 'username=admin' --data-urlencode "password=$UPW"
fi
api "$BASE/api/auth/session" | grep -q '"authenticated":true' && ok "signed in" || fail "login failed"
SVC_UID=$(id -u saopanel)
log "saopanel uid: $SVC_UID"

log
log "### 1. the tiny panel lives under 64M, and is not being throttled"
MEM=$(systemctl show saopanel -p MemoryHigh -p MemoryCurrent -p MemoryPeak)
log "unit   : $(printf '%s' "$MEM" | tr '\n' ' ')"
HIGH=$(printf '%s' "$MEM" | sed -n 's/^MemoryHigh=\([0-9]*\).*/\1/p')
[ "$HIGH" = 67108864 ] && ok "MemoryHigh=64M on the unit" || fail "MemoryHigh=$HIGH, want 67108864"
CG=$(systemctl show saopanel -p ControlGroup | cut -d= -f2)
if [ -n "$CG" ] && [ -r "/sys/fs/cgroup$CG/memory.high" ]; then
	log "cgroup : $(cat "/sys/fs/cgroup$CG/memory.high") high / $(cat "/sys/fs/cgroup$CG/memory.current") now"
	[ "$(cat "/sys/fs/cgroup$CG/memory.high")" = 67108864 ] && ok "kernel memory.high is 64M" || fail "kernel memory.high differs"
	EV=$(grep -c '^high [1-9]' "/sys/fs/cgroup$CG/memory.events" || true)
	[ "$EV" = 0 ] && ok "memory.events high 0 (never throttled)" || fail "memory.events shows throttling"
else
	fail "no cgroup for saopanel (ControlGroup=$CG)"
fi

log
log "### 2. a task created without run_as runs as saopanel"
api -X DELETE "$BASE/api/cron/tasks/tail-default" >/dev/null 2>&1
R=$(api -X POST "$BASE/api/cron/tasks" -d '{"id":"tail-default","name":"tail default","expr":"@every 1h","command":"/usr/bin/id -u"}')
log "create : $(printf '%s' "$R" | head -c 200)"
RUNAS=$(field "$(printf '%s' "$R" | tr '{' '\n' | grep '"run_as"')" run_as)
[ "$RUNAS" = saopanel ] && ok "stored run_as=${RUNAS}" || fail "stored run_as=${RUNAS}"
J=$(jobid "$(api -X POST "$BASE/api/cron/tasks/tail-default/run")")
STATE=$(waitjob "$J" 60)
log "job    : $J $STATE"
OUT=$(joboutput "$J")
log "output : $(printf '%s' "$OUT" | tr '\n' ' ')"
[ "$STATE" = succeeded ] && [ "$(printf '%s' "$OUT" | tr -d '[:space:]')" = "$SVC_UID" ] &&
	ok "the job really ran as uid $SVC_UID" || fail "job ran as '$(printf '%s' "$OUT" | tr -d '[:space:]')', want $SVC_UID"

log
log "### 3. a root task needs an approval and its name typed"
api -X DELETE "$BASE/api/cron/tasks/tail-root" >/dev/null 2>&1
R=$(api -X POST "$BASE/api/cron/tasks" -d '{"id":"tail-root","name":"tail root","expr":"@every 1h","command":"/usr/bin/id -u","run_as":"root"}')
log "no     : $(printf '%s' "$R" | head -c 160)"
case "$R" in
*root_needs_approval* | *root_task_needs_approval* | *confirm*) ok "refused without the gate" ;;
*) fail "root task accepted without the gate: $R" ;;
esac
R=$(api -X POST "$BASE/api/cron/tasks" -d '{"id":"tail-root","name":"tail root","expr":"@every 1h","command":"/usr/bin/id -u","run_as":"root","confirm":"tail root"}')
log "nonoce : $(printf '%s' "$R" | head -c 160)"
case "$R" in
*approval* | *root_needs_approval*) ok "still refused without the approval nonce" ;;
*) fail "root task accepted without a nonce: $R" ;;
esac
A=$(api -X POST "$BASE/api/cron/tasks/root-approval" -d '{"action":"save","id":"tail-root","name":"tail root","expr":"@every 1h","command":"/usr/bin/id -u","run_as":"root","confirm":"tail root"}')
NONCE=$(field "$A" nonce)
log "approve: $(printf '%s' "$A" | head -c 120)"
[ -n "$NONCE" ] && ok "approval minted" || fail "no approval nonce: $A"
R=$(api -X POST "$BASE/api/cron/tasks" -d "{\"id\":\"tail-root\",\"name\":\"tail root\",\"expr\":\"@every 1h\",\"command\":\"/usr/bin/id -u\",\"run_as\":\"root\",\"confirm\":\"tail root\",\"approval\":\"$NONCE\"}")
log "create : $(printf '%s' "$R" | head -c 200)"
case "$R" in
*'"run_as":"root"'*) ok "root task created with approval" ;;
*) fail "root task not created: $R" ;;
esac
# Running it is a second, separately approved action.
A=$(api -X POST "$BASE/api/cron/tasks/root-approval" -d '{"action":"run","id":"tail-root","confirm":"tail root"}')
NONCE=$(field "$A" nonce)
J=$(jobid "$(api -X POST "$BASE/api/cron/tasks/tail-root/run" -d "{\"confirm\":\"tail root\",\"approval\":\"$NONCE\"}")")
STATE=$(waitjob "$J" 60)
OUT=$(joboutput "$J")
log "run    : $J $STATE -> $(printf '%s' "$OUT" | tr '\n' ' ')"
[ "$STATE" = succeeded ] && [ "$(printf '%s' "$OUT" | tr -d '[:space:]')" = 0 ] &&
	ok "the root job really ran as uid 0" || fail "root job output '$(printf '%s' "$OUT" | tr -d '[:space:]')'"

log
log "### 4. @reboot runs once per boot, not once per panel start"
# A fresh id per run: the job history is append-only, so a fixed id would count
# the previous run's job and call it a second boot.
RB="tail-reboot-$$"
R=$(api -X POST "$BASE/api/cron/tasks" -d "{\"id\":\"$RB\",\"name\":\"tail reboot\",\"expr\":\"@reboot\",\"command\":\"/usr/bin/id -u\"}")
log "create : $(printf '%s' "$R" | head -c 160)"
count() { api "$BASE/api/cron/tasks/$RB/history" 2>/dev/null | sed -n 's/.*"count":\([0-9]*\).*/\1/p'; }
systemctl restart saopanel
waited=0
while [ "$waited" -lt 60 ]; do
	C0=$(count)
	[ -n "$C0" ] && [ "$C0" -ge 1 ] 2>/dev/null && break
	sleep 2
	waited=$((waited + 2))
done
sleep 2
C1=$(count)
log "first  : $C1 run(s) after one panel start"
[ "$C1" = 1 ] && ok "@reboot ran once at start" || fail "@reboot ran $C1 times at start"
systemctl restart saopanel
sleep 20
C2=$(count)
log "second : $C2 run(s) after a second panel start, same boot"
[ "$C2" = 1 ] && ok "a restart in the same boot is not a new boot" || fail "@reboot re-ran on restart ($C2)"
grep -q 'already ran in this boot' <(journalctl -u saopanel --no-pager -n 200 2>/dev/null) &&
	ok "the panel says why it skipped: already ran in this boot" ||
	log "note   : no skip line in the last 200 journal lines"
log "boot_id: $(cat /proc/sys/kernel/random/boot_id)"

log
log "### summary"
log "fails  : $FAILS"
[ "$FAILS" -eq 0 ] || exit 1
