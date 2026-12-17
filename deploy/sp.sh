#!/usr/bin/env bash
#
# sp — saopanel's small management command (the panel's "bt").
#
#   sp                  status and a menu (when stdin is a terminal)
#   sp status           panel + agent units and a health probe
#   sp start|stop|restart|reload
#   sp info             version, port, URLs, root
#   sp logs [-f] [n]    journal (last n lines, or follow)
#   sp update [args]    run the cached installer with --upgrade
#   sp uninstall [--purge] [--yes]
#   sp doctor           layout check + health probe
#   sp version
#
# Everything privileged needs root. sp never edits panel.yaml itself: ports and
# entrance settings stay in the panel UI (or the installer), so there is one
# writer for the config file.
set -u

ROOT=${SAOPANEL_ROOT:-/opt/saopanel}
BIN=$ROOT/bin/saopanel
CONFIG=$ROOT/etc/panel.yaml
URL_FILE=$ROOT/etc/url.txt
VERSION_FILE=$ROOT/VERSION
CACHED_INSTALLER=$ROOT/etc/install.sh
PANEL_SVC=${SAOPANEL_SERVICE:-saopanel}
AGENT_SVC=${SAOPANEL_AGENT_SERVICE:-saopanel-agent}
SP_TMP_DIR=""

say() { printf '%s\n' "$*"; }
note() { printf '  %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

require_root() {
	[ "$(id -u)" -eq 0 ] || die "需要 root：sudo sp $*"
}

unit_state() {
	systemctl is-active --quiet "$1" 2>/dev/null && printf 'active' || printf 'inactive'
}

panel_version() {
	if [ -x "$BIN" ]; then
		"$BIN" -version 2>/dev/null | awk 'NR == 1 {print $2}'
	elif [ -r "$VERSION_FILE" ]; then
		tr -d '[:space:]' <"$VERSION_FILE"
	else
		printf 'unknown'
	fi
}

panel_port() {
	local p=""
	if [ -r "$CONFIG" ]; then
		p=$(awk '
			/^http:/ { inhttp = 1; next }
			inhttp && /^[^[:space:]]/ { inhttp = 0 }
			inhttp && $1 == "port:" { gsub(/[^0-9]/, "", $2); print $2; exit }
		' "$CONFIG")
		[ -n "$p" ] || p=$(awk '
			/^listen:/ {
				v = $2; sub(/.*:/, "", v); gsub(/["[:space:]]/, "", v); print v; exit
			}
		' "$CONFIG")
	fi
	printf '%s' "${p:-8080}"
}

panel_health() {
	[ -x "$BIN" ] || { printf 'unknown'; return; }
	"$BIN" healthcheck -addr "127.0.0.1:$(panel_port)" -quiet >/dev/null 2>&1 &&
		printf 'healthy' || printf 'unhealthy'
}

panel_mirror_mode() {
	local mode=""
	if [ -r "$CONFIG" ]; then
		mode=$(awk '
			BEGIN { in_mirror = 0 }
			/^mirror:[[:space:]]*$/ { in_mirror = 1; next }
			in_mirror && /^[^[:space:]#]/ { in_mirror = 0 }
			in_mirror && /^[[:space:]]+mode:/ {
				v = $0
				sub(/^[[:space:]]+mode:[[:space:]]*/, "", v)
				sub(/[[:space:]]*#.*$/, "", v)
				gsub(/["\047]/, "", v)
				gsub(/[[:space:]]/, "", v)
				print tolower(v)
				exit
			}
		' "$CONFIG" 2>/dev/null || true)
	fi
	case "$mode" in
	auto | direct | mirror) printf '%s' "$mode" ;;
	*) printf auto ;;
	esac
}

print_urls() {
	if [ -r "$URL_FILE" ]; then
		grep -v '^[[:space:]]*#' "$URL_FILE" | sed '/^[[:space:]]*$/d'
	fi
}

print_info() {
	local version port
	version=$(panel_version)
	port=$(panel_port)
	say "saopanel $version"
	say ""
	note "root    : $ROOT"
	note "port    : $port"
	note "panel   : $(unit_state "$PANEL_SVC")"
	note "agent   : $(unit_state "$AGENT_SVC")"
	note "health  : $(panel_health)"
	local urls
	urls=$(print_urls)
	if [ -n "$urls" ]; then
		say ""
		say "  access  :"
		printf '%s\n' "$urls" | sed 's/^/  /'
	else
		note "url file: $URL_FILE (missing; run: $BIN url -config $CONFIG)"
	fi
}

cmd_status() {
	print_info
}

cmd_info() {
	print_info
}

cmd_start() {
	require_root start
	systemctl start "$PANEL_SVC" || die "start $PANEL_SVC failed"
	sleep 1
	print_info
}

cmd_stop() {
	require_root stop
	systemctl stop "$PANEL_SVC" || die "stop $PANEL_SVC failed"
	say "stopped $PANEL_SVC"
}

cmd_restart() {
	require_root restart
	systemctl restart "$PANEL_SVC" || die "restart $PANEL_SVC failed"
	sleep 1
	print_info
}

cmd_reload() {
	require_root reload
	systemctl reload "$PANEL_SVC" || die "reload $PANEL_SVC failed (the unit may not support reload; use restart)"
}

cmd_logs() {
	local follow=false lines=50
	for arg in "$@"; do
		case "$arg" in
		-f | --follow) follow=true ;;
		'' | *[!0-9]*) ;;
		*) lines=$arg ;;
		esac
	done
	require_root logs
	if $follow; then
		exec journalctl -u "$PANEL_SVC" -n "$lines" -f --no-pager
	fi
	journalctl -u "$PANEL_SVC" -n "$lines" --no-pager
}

download_url() {
	local url=$1 out=$2
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 \
			--connect-timeout 5 --max-time 120 --speed-time 15 --speed-limit 1 \
			-o "$out" "$url"
		return
	elif command -v wget >/dev/null 2>&1; then
		wget -q --https-only --timeout=5 --tries=1 -O "$out" "$url"
		return
	fi
	return 1
}

download_installer_from() {
	local base=$1 dir=$2
	rm -f "$dir/install.sh" "$dir/install.sh.sha256"
	download_url "$base/install.sh" "$dir/install.sh" || {
		rm -f "$dir/install.sh"
		return 1
	}
	download_url "$base/install.sh.sha256" "$dir/install.sh.sha256" || {
		rm -f "$dir/install.sh" "$dir/install.sh.sha256"
		return 1
	}
	# HubProxy mirrors may rewrite the baked GitHub anchor in text assets by
	# prefixing https://127.0.0.1/. Restore that one line before comparing the
	# sidecar SHA, which covers the original GitHub asset.
	sed -i 's#^BUILTIN_RELEASE_BASE_URL="https://127\.0\.0\.1/https://github\.com/#BUILTIN_RELEASE_BASE_URL="https://github.com/#' \
		"$dir/install.sh" 2>/dev/null || true
	(cd "$dir" && sha256sum -c install.sh.sha256 >/dev/null 2>&1) || {
		rm -f "$dir/install.sh" "$dir/install.sh.sha256"
		return 1
	}
}

download_installer() {
	local out=$1 dir mode gh base bases=()
	dir=$(dirname "$out")
	mode=$(panel_mirror_mode)
	gh="https://github.com/Asunano/saopanel/releases/latest/download"
	case "$mode" in
	direct) bases=("$gh") ;;
	mirror)
		bases=("https://mirror-axis.drxian.qzz.io/$gh" "https://v4.gh-proxy.org/$gh")
		;;
	*)
		bases=("$gh" "https://mirror-axis.drxian.qzz.io/$gh" "https://v4.gh-proxy.org/$gh")
		;;
	esac
	for base in "${bases[@]}"; do
		if download_installer_from "$base" "$dir"; then
			printf '%s' "$dir/install.sh"
			return 0
		fi
	done
	return 1
}

installer_path() {
	if [ -r "$CACHED_INSTALLER" ]; then
		printf '%s' "$CACHED_INSTALLER"
		return 0
	fi
	local tmp
	tmp=$(mktemp -d) || return 1
	if ! download_installer "$tmp/install.sh" >/dev/null; then
		rm -rf "$tmp"
		return 1
	fi
	SP_TMP_DIR=$tmp
	printf '%s' "$tmp/install.sh"
}

cleanup_tmp() {
	if [ -n "$SP_TMP_DIR" ] && [ -d "$SP_TMP_DIR" ]; then
		rm -rf "$SP_TMP_DIR"
		SP_TMP_DIR=""
	fi
}

has_mirror_mode_arg() {
	local arg
	for arg in "$@"; do
		case "$arg" in
		--mirror-mode | --mirror-mode=*) return 0 ;;
		esac
	done
	return 1
}

cmd_update() {
	require_root update
	say "正在升级 saopanel（沿用当前配置）..."
	local installer mode
	mode=$(panel_mirror_mode)
	installer=$(installer_path) || die "无法取得 install.sh；请手动下载最新版安装脚本"
	export SAOPANEL_TASK_TRIGGER=cli
	if has_mirror_mode_arg "$@"; then
		bash "$installer" --upgrade "$@" || {
			cleanup_tmp
			die "升级失败"
		}
	else
		bash "$installer" --upgrade --mirror-mode "$mode" "$@" || {
			cleanup_tmp
			die "升级失败"
		}
	fi
	cleanup_tmp
	print_info
}

cmd_uninstall() {
	require_root uninstall
	local purge=false yes=false arg
	for arg in "$@"; do
		case "$arg" in
		--purge) purge=true ;;
		-y | --yes) yes=true ;;
		*) die "未知参数：$arg（可用：--purge --yes）" ;;
		esac
	done
	if ! $yes; then
		if $purge; then
			printf '这会删除 %s 下的全部数据（数据库、站点文件、配置）。输入 purge 确认： ' "$ROOT"
			read -r answer || exit 1
			[ "$answer" = "purge" ] || { say "已取消"; exit 0; }
		else
			printf '卸载会停止并删除服务与二进制，保留数据。继续？[y/N] '
			read -r answer || exit 1
			case "$answer" in y | Y | yes) ;; *) say "已取消"; exit 0 ;; esac
		fi
	fi
	local installer
	installer=$(installer_path) || die "无法取得 install.sh；请手动执行安装脚本 --uninstall"
	if $purge; then
		bash "$installer" --uninstall --purge
	else
		bash "$installer" --uninstall
	fi
	cleanup_tmp
}

cmd_doctor() {
	local rc=0
	print_info
	say ""
	if [ -x "$BIN" ]; then
		"$BIN" paths --check 2>&1 || rc=1
	else
		warn "缺少 $BIN"
		rc=1
	fi
	if [ ! -x "$BIN" ] || ! "$BIN" healthcheck -addr "127.0.0.1:$(panel_port)" -quiet >/dev/null 2>&1; then
		warn "健康检查失败：$BIN healthcheck -addr 127.0.0.1:$(panel_port)"
		rc=1
	fi
	return $rc
}

menu() {
	print_info
	while :; do
		say ""
		say "  1) 状态    2) 重启    3) 停止    4) 启动"
		say "  5) 日志    6) 更新    7) 卸载    8) 体检    0) 退出"
		printf '请选择：'
		read -r choice || exit 0
		case "$choice" in
		1) print_info ;;
		2) cmd_restart ;;
		3) cmd_stop ;;
		4) cmd_start ;;
		5) cmd_logs 50 ;;
		6) cmd_update ;;
		7) cmd_uninstall ;;
		8) cmd_doctor ;;
		0 | q | Q) exit 0 ;;
		*) say "无效选项：$choice" ;;
		esac
	done
}

usage() {
	cat <<'EOF'
sp — saopanel 管理命令

usage: sp [command]

  (none)                 显示状态；在终端里打开菜单
  status                 服务状态、健康与访问地址
  info                   版本、端口、目录
  start|stop|restart|reload
  logs [-f] [行数]       查看日志（默认 50 行）
  update [安装器参数]    升级到最新版（沿用当前配置与镜像源设置；其他安装器参数透传）
  uninstall [--purge] [--yes]
  doctor                 路径与健康检查
  version
EOF
}

[ -x "$BIN" ] || [ -r "$CONFIG" ] || die "找不到 saopanel 安装：$ROOT"

case "${1:-}" in
'' )
	if [ -t 0 ]; then
		menu
	else
		print_info
	fi
	;;
status) cmd_status ;;
info) cmd_info ;;
start) cmd_start ;;
stop) cmd_stop ;;
restart) cmd_restart ;;
reload) cmd_reload ;;
logs) shift; cmd_logs "$@" ;;
update) shift; cmd_update "$@" ;;
uninstall) shift; cmd_uninstall "$@" ;;
doctor) cmd_doctor ;;
version) panel_version; say "" ;;
-h | --help | help) usage ;;
*) usage >&2; exit 2 ;;
esac
