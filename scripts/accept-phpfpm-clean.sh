#!/bin/sh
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

# Clean-room PHP-FPM app acceptance. Run as root inside a disposable Debian 12
# systemd container. It starts its own panel/agent, installs the public PHP-FPM
# manifest, checks the unit and extension set, then uninstalls and reinstalls.
#
# Required:
#   PANEL_BIN, AGENT_BIN, APPS_BASE_URL (e.g. https://saopanel.losn.cc/apps)
# Optional:
#   DATA_DIR (default /var/lib/saopanel), PORT (default 18180)
#   MANIFEST_DIR (default $DATA_DIR/../saopanel-apps-manifests)
set -eu

if [ "${1:-}" = "--help" ]; then
	sed -n '2,12p' "$0"
	exit 0
fi

PANEL_BIN=${PANEL_BIN:?PANEL_BIN is required}
AGENT_BIN=${AGENT_BIN:?AGENT_BIN is required}
APPS_BASE_URL=${APPS_BASE_URL:?APPS_BASE_URL is required}
DATA_DIR=${DATA_DIR:-/var/lib/saopanel}
PORT=${PORT:-18180}
MANIFEST_DIR=${MANIFEST_DIR:-/var/lib/saopanel-apps-manifests}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-CleanRoom!2026}

[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 2; }
command -v systemctl >/dev/null || { echo "systemd is required" >&2; exit 2; }
getent passwd saopanel >/dev/null || {
	groupadd -r saopanel
	useradd -r -g saopanel -s /usr/sbin/nologin -d /nonexistent saopanel
}

work=$(mktemp -d)
panel_pid=
agent_pid=
cleanup() {
	[ -n "$panel_pid" ] && kill "$panel_pid" 2>/dev/null || true
	[ -n "$agent_pid" ] && kill "$agent_pid" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT INT TERM

mkdir -p "$DATA_DIR" "$MANIFEST_DIR"
curl -fsSL "$APPS_BASE_URL/php-fpm.yaml" -o "$MANIFEST_DIR/php-fpm.yaml"
mkdir -p "$DATA_DIR/agent"
cat >"$work/panel.yaml" <<EOF
data_dir: "$DATA_DIR"
listen: "127.0.0.1:$PORT"
http:
  port: $PORT
security:
  entrance:
    enabled: false
    path: "clean-room"
EOF
cat >"$work/agent.yaml" <<EOF
data_dir: "$DATA_DIR/agent"
server: "ws://127.0.0.1:$PORT/agent"
EOF

SAOPANEL_APP_DIR="$MANIFEST_DIR" "$PANEL_BIN" serve -config "$work/panel.yaml" >"$work/panel.log" 2>&1 &
panel_pid=$!
sleep 2
SAOPANEL_APP_DIR="$MANIFEST_DIR" "$AGENT_BIN" -config "$work/agent.yaml" \
	-token-file "$DATA_DIR/agent.token" >"$work/agent.log" 2>&1 &
agent_pid=$!
sleep 3

api="http://127.0.0.1:$PORT/api"
json='Content-Type: application/json'
curl -fsS -H "$json" -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" \
	"$api/auth/setup" >/dev/null
jar="$work/cookies"
curl -fsS -c "$jar" -H "$json" -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" \
	"$api/auth/login" >/dev/null

wait_state() {
	want=$1
	i=0
	while [ "$i" -lt 120 ]; do
		state=$(curl -fsS -b "$jar" "$api/appstore/apps" | sed -n 's/.*"state":"\([^"]*\)".*/\1/p')
		[ "$state" = "$want" ] && return 0
		i=$((i + 1))
		sleep 1
	done
	echo "app did not reach $want (last $state)" >&2
	return 1
}

curl -fsS -b "$jar" -H "$json" -d '{"id":"php-fpm"}' "$api/appstore/install" >/dev/null
wait_state running
systemctl is-active --quiet saopanel-php-fpm
prefix="$DATA_DIR/apps/php-fpm/current"
"$prefix/sbin/php-fpm" -m >"$work/modules"
for ext in mysqli pdo_mysql mbstring zip gd sodium; do
	grep -qix "$ext" "$work/modules" || { echo "missing extension $ext" >&2; exit 1; }
done

curl -fsS -b "$jar" -H "$json" -d '{"id":"php-fpm"}' "$api/appstore/uninstall" >/dev/null
wait_state not_installed
curl -fsS -b "$jar" -H "$json" -d '{"id":"php-fpm"}' "$api/appstore/install" >/dev/null
wait_state running
systemctl is-active --quiet saopanel-php-fpm

echo "clean-room php-fpm: PASS data=$DATA_DIR port=$PORT"
