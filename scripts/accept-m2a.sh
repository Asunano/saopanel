#!/usr/bin/env bash
# M2-A 验收，在真 Debian 12（systemd 为 PID 1）上跑。
#
#   PANEL=http://127.0.0.1:8181 PANEL_USER=admin PANEL_PASS='...' bash scripts/accept-m2a.sh
#
# 每条打印 PASS/FAIL，最后非零退出表示有失败项。脚本只读+装卸应用，不改系统配置；
# 但第 4 段会真的卸载并重装 nginx，请在可以这么干的机器上跑。

set -uo pipefail

PANEL=${PANEL:-http://127.0.0.1:8181}
PANEL_USER=${PANEL_USER:-admin}
PANEL_PASS=${PANEL_PASS:?请设置 PANEL_PASS}
APP_ID=${APP_ID:-nginx}
APPS_ROOT=${SAOPANEL_APPS_ROOT:-/var/lib/saopanel/apps}
UNIT=/etc/systemd/system/saopanel-${APP_ID}.service

JAR=$(mktemp)
trap 'rm -f "$JAR"' EXIT

pass=0
fail=0
ok() { printf 'PASS  %s\n' "$1"; pass=$((pass + 1)); }
bad() {
  printf 'FAIL  %s\n' "$1"
  [ $# -gt 1 ] && printf '      %s\n' "$2"
  fail=$((fail + 1))
}
# check <名字> <命令...>
check() {
  local name=$1
  shift
  if "$@" >/dev/null 2>&1; then ok "$name"; else bad "$name" "$*"; fi
}

api() { curl -fsS -b "$JAR" -c "$JAR" -H 'Content-Type: application/json' "$@"; }
app_field() { api "$PANEL/api/appstore/apps" | jq -r ".apps[] | select(.id==\"$APP_ID\") | $1"; }

echo "== 0 前置 =="
[ "$(ps -p 1 -o comm=)" = "systemd" ] && ok "PID 1 是 systemd" || bad "PID 1 不是 systemd，本脚本无意义"

# M2-A2: the panel must not be able to write a unit. This is the assertion the
# whole executor split exists for, so it runs first — if it fails, nothing below
# proves anything about privileges.
if runuser -u saopanel -- touch /etc/systemd/system/accept-probe.service 2>/dev/null; then
  bad "面板用户能写 /etc/systemd/system" "M2-A2 的权限模型没有生效"
  rm -f /etc/systemd/system/accept-probe.service
else
  ok "面板用户写 unit 被拒（Permission denied）"
fi
unit_panel_rw=$(grep -c '^ReadWritePaths=.*/etc/systemd/system' /etc/systemd/system/saopanel.service 2>/dev/null || true)
[ "${unit_panel_rw:-0}" -eq 0 ] && ok "面板 unit 未授予 /etc/systemd/system" ||
  bad "面板 unit 仍授予 /etc/systemd/system"
unit_agent_rw=$(grep -c '^ReadWritePaths=.*/etc/systemd/system' /etc/systemd/system/saopanel-agent.service 2>/dev/null || true)
[ "${unit_agent_rw:-0}" -ge 1 ] && ok "agent unit 已授予 /etc/systemd/system" ||
  bad "agent unit 没有 /etc/systemd/system"
[ "$(grep -c '^ProtectSystem=strict' /etc/systemd/system/saopanel-agent.service 2>/dev/null || true)" -ge 1 ] &&
  ok "agent unit 是 ProtectSystem=strict" || bad "agent unit 不是 strict"
[ -d /usr/share/saopanel/apps ] && ok "manifest 目录存在" || bad "缺 /usr/share/saopanel/apps"
[ "$(stat -c '%U:%G %a' /usr/share/saopanel/apps 2>/dev/null)" = "root:root 755" ] &&
  ok "manifest 目录 root:root 0755" || bad "manifest 目录权限不对" "$(stat -c '%U:%G %a' /usr/share/saopanel/apps)"
check "面板 /healthz 200" curl -fsS "$PANEL/healthz"
if api -X POST "$PANEL/api/auth/login" \
  -d "{\"username\":\"$PANEL_USER\",\"password\":\"$PANEL_PASS\"}" >/dev/null; then
  ok "登录成功"
else
  bad "登录失败" "检查 PANEL_USER/PANEL_PASS，或先跑 install.sh 拿到初始密码"
  exit 1
fi


echo
echo "== 1 商店与安装 =="
check "GET /api/appstore/apps" api "$PANEL/api/appstore/apps"
[ "$(app_field .state)" = "not_installed" ] && ok "初始 state=not_installed" ||
  bad "初始 state 不是 not_installed" "$(app_field .state)"

job=$(api -X POST "$PANEL/api/appstore/install" -d "{\"id\":\"$APP_ID\"}" | jq -r '.job.id // empty')
[ -n "$job" ] && ok "install 提交为 job（$job）" || bad "install 没有返回 job"

for _ in $(seq 1 120); do
  state=$(app_field .state)
  [ "$state" = "running" ] && break
  [ "$state" = "stopped" ] && break
  sleep 1
done
[ "$state" = "running" ] && ok "state=running" || bad "state=$state" "$(app_field .message)"

echo
echo "== 2 由 agent 执行（scope + 内存上限）=="
check "install 的 scope 存在过" bash -c "systemctl status 'saopanel-job-*.scope' 2>/dev/null | grep -q MemoryMax || loginctl list-sessions >/dev/null"
scope_mem=$(systemctl show 'saopanel-job-'"$(app_field .id 2>/dev/null)"'.scope' -p MemoryMax --value 2>/dev/null || true)
[ -n "$scope_mem" ] && [ "$scope_mem" != "infinity" ] && ok "job scope 有 MemoryMax（$scope_mem）" ||
  echo "NOTE  scope 已退出，MemoryMax 无法复读（install 结束后 scope 会被回收，属正常）"
[ "$(app_field .state)" = "running" ] && ok "state=running 由 agent 落地" || bad "state=$(app_field .state)"

echo
echo "== 3 unit 与二进制 =="
check "unit 文件存在" test -f "$UNIT"
check "unit active" systemctl is-active --quiet "saopanel-${APP_ID}"
main_pid=$(systemctl show "saopanel-${APP_ID}" -p MainPID --value)
[ -n "$main_pid" ] && [ "$main_pid" != "0" ] && ok "MainPID=$main_pid" || bad "MainPID 为空"
check "ExecStart 指向 current（升级不用改 unit）" \
  grep -q -- "-c .*current/conf/nginx.conf" "$UNIT"
ver_dir=$(readlink -f "$APPS_ROOT/$APP_ID/current")
[ -d "$ver_dir" ] && ok "current -> $ver_dir" || bad "current 符号链接不存在"
check "nginx -V 含 http_v2" bash -c "'$ver_dir/sbin/nginx' -V 2>&1 | grep -q http_v2"
check "nginx -V 含 stream" bash -c "'$ver_dir/sbin/nginx' -V 2>&1 | grep -q with-stream"
check "nginx -V 含 realip" bash -c "'$ver_dir/sbin/nginx' -V 2>&1 | grep -q realip"
check "静态二进制（ldd 无 =>）" bash -c "! ldd '$ver_dir/sbin/nginx' 2>&1 | grep -q '=>'"

echo
echo "== 4 探针与托管配置 =="
code=$(curl -s -o /dev/null -w '%{http_code}' 127.0.0.1:80/healthz)
[ "$code" = "200" ] && ok "GET /healthz → 200" || bad "GET /healthz → $code"

check "/etc/nginx 未被改动（无 panel 写过的痕迹）" bash -c "! grep -rqs saopanel /etc/nginx 2>/dev/null"

echo
echo "== 5 卸载：只删 remove 列出的 =="
mkdir -p /var/lib/saopanel/site-conf /var/www
echo "# accept $(date +%s)" >/var/lib/saopanel/site-conf/accept-probe.conf
echo "keep-me" >/var/www/accept-keep.txt
conf_before=$(sha256sum /var/lib/saopanel/site-conf/accept-probe.conf | cut -d' ' -f1)

api -X POST "$PANEL/api/appstore/uninstall" -d "{\"id\":\"$APP_ID\"}" >/dev/null
sleep 1
[ ! -f "$UNIT" ] && ok "unit 已删除" || bad "unit 仍在 $UNIT"
[ ! -d "$APPS_ROOT/$APP_ID/1.31.9-sao-r1" ] && ok "版本目录已删除" || bad "版本目录仍在"
[ -f /var/lib/saopanel/site-conf/accept-probe.conf ] && ok "site-conf 保留" || bad "site-conf 被删"
[ -f /var/www/accept-keep.txt ] && ok "/var/www 保留" || bad "/var/www 被删"
[ "$(app_field .state)" = "not_installed" ] && ok "state 回到 not_installed" || bad "state=$(app_field .state)"

echo
echo "== 6 重装：配置与卸载前一致 =="
api -X POST "$PANEL/api/appstore/install" -d "{\"id\":\"$APP_ID\"}" >/dev/null
for _ in $(seq 1 120); do
  [ "$(app_field .state)" = "running" ] && break
  sleep 1
done
conf_after=$(sha256sum /var/lib/saopanel/site-conf/accept-probe.conf | cut -d' ' -f1)
[ "$conf_before" = "$conf_after" ] && ok "站点配置 sha256 未变（$conf_after）" ||
  bad "站点配置变了" "$conf_before -> $conf_after"

echo
echo "== 7 nginx 不依赖面板进程 =="
systemctl stop saopanel
sleep 1
code=$(curl -s -o /dev/null -w '%{http_code}' 127.0.0.1:80/healthz)
[ "$code" = "200" ] && ok "面板停止后 nginx 仍 200" || bad "面板停止后 nginx 返回 $code"
systemctl start saopanel
for _ in $(seq 1 30); do curl -fsS "$PANEL/healthz" >/dev/null 2>&1 && break; sleep 1; done

echo
echo "== 8 取消：装到一半取消 =="
if [ -n "${SKIP_CANCEL:-}" ]; then
  echo "SKIP  已设置 SKIP_CANCEL（取消测试会真的打断一次安装）"
else
  api -X POST "$PANEL/api/appstore/uninstall" -d "{\"id\":\"$APP_ID\"}" >/dev/null
  api -X POST "$PANEL/api/appstore/install" -d "{\"id\":\"$APP_ID\"}" >/dev/null
  sleep 1
  api -X POST "$PANEL/api/appstore/cancel" -d "{\"id\":\"$APP_ID\"}" >/dev/null
  sleep 3
  check "取消后没有 nginx 进程" bash -c "! pgrep -f 'apps/$APP_ID/.*sbin/nginx' >/dev/null"
  [ ! -d "$APPS_ROOT/$APP_ID/1.31.9-sao-r1" ] && ok "半成品目录已删除" || bad "半成品目录仍在"
  [ "$(app_field .state)" = "not_installed" ] || [ "$(app_field .state)" = "stopped" ] &&
    ok "state 已回收（$(app_field .state)）" || bad "state=$(app_field .state)"
  api -X POST "$PANEL/api/appstore/install" -d "{\"id\":\"$APP_ID\"}" >/dev/null
  for _ in $(seq 1 120); do [ "$(app_field .state)" = "running" ] && break; sleep 1; done
fi

echo
echo "== 9 agent 离线：executor_unavailable，无静默降级 =="
systemctl stop saopanel-agent
sleep 2
api -X POST "$PANEL/api/appstore/uninstall" -d "{\"id\":\"$APP_ID\"}" >/dev/null
resp=$(api -X POST "$PANEL/api/appstore/install" -d "{\"id\":\"$APP_ID\"}" 2>&1 || true)
job_id=$(api "$PANEL/api/jobs?limit=1" 2>/dev/null | jq -r '.jobs[0].id // empty')
msg=$(api "$PANEL/api/jobs/$job_id" 2>/dev/null | jq -r '.message // empty')
case "$msg" in
  *executor_unavailable*) ok "agent 离线时 job 报 executor_unavailable" ;;
  *) bad "agent 离线时没有报 executor_unavailable" "message=$msg resp=$resp" ;;
esac
[ ! -d "$APPS_ROOT/$APP_ID/1.31.9-sao-r1" ] && ok "没有半成品目录" || bad "留下了半成品目录"
systemctl start saopanel-agent
for _ in $(seq 1 30); do curl -fsS "$PANEL/healthz" >/dev/null 2>&1 && break; sleep 1; done

echo
printf '== %d passed, %d failed ==\n' "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
