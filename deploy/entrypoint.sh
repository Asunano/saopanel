#!/bin/sh
# Panel and node agent in one container.
#
# The two processes are separate on purpose (the agent is the half that owns
# files and services), but a single-container deployment is a legitimate shape:
# the agent connects over loopback and the panel is the thing an operator opens.
# What a container cannot give the agent is systemd, so anything that starts or
# reloads a unit still fails here; deploy/README.md says which features that
# leaves out.
#
# SAOPANEL_AGENT=off runs the panel alone (the old control-plane-only shape).
set -eu

ROOT=${SAOPANEL_ROOT:-/opt/saopanel}
LISTEN=${SAOPANEL_LISTEN:-:8080}
AGENT=${SAOPANEL_AGENT:-on}

PANEL_CONF="$ROOT/etc/panel.yaml"
AGENT_CONF="$ROOT/etc/agent/agent.yaml"
TOKEN="$ROOT/state/node.token"

port=${LISTEN##*:}
[ -n "$port" ] || port=8080

panel_args="serve"
[ -f "$PANEL_CONF" ] && panel_args="serve -config $PANEL_CONF"

if [ "$AGENT" = "off" ]; then
	exec saopanel $panel_args
fi

# The share and manifests slots are where the app store reads from; a container
# gets them from a mounted volume, but the directory has to exist.
mkdir -p "$ROOT/share/manifests" "$ROOT/state/site-conf" "$ROOT/state/site-trash" \
	"$ROOT/state/certs" "$ROOT/state/acme" "$ROOT/state/backups" "$ROOT/state/snapshots" \
	"$ROOT/state/work" "$ROOT/log/sites" "$ROOT/log/apps" "$ROOT/data" "$ROOT/apps" "$ROOT/www"

# systemd creates RuntimeDirectory= per unit; a direct-run app has no systemd, so
# the shared socket directories are the image's job. php-fpm binds
# /run/saopanel/php/php-fpm83.sock and refuses to start if the directory is
# missing or not writable by its account.
for d in /run/saopanel/php /run/saopanel/mariadb /run/saopanel/postgresql; do
	mkdir -p "$d"
done
# log/apps is written by two accounts: nginx runs as saopanel, php-fpm and the
# database servers as their own. A shared group is what a host gets from
# install.sh (saopanel joins www-php); in the image the directory is group-writable
# and setgid so a new file keeps the group.
chgrp www-php "$ROOT/log/apps" 2>/dev/null || true
chmod 2775 "$ROOT/log/apps" 2>/dev/null || true
# A log file created by an earlier run belongs to whoever ran it then (a root
# config test creates one). Group-write on the files is what lets the next
# account append instead of failing with EACCES at startup.
chgrp -R www-php "$ROOT/log/apps" 2>/dev/null || true
chmod -R g+w "$ROOT/log/apps" 2>/dev/null || true

chown -R www-php:www-php /run/saopanel/php 2>/dev/null || true
chown -R mysql:mysql /run/saopanel/mariadb 2>/dev/null || true
chown -R postgres:postgres /run/saopanel/postgresql 2>/dev/null || true

# The agent's config is generated once and kept: a deployment that mounts its own
# agent.yaml (a different node name, a remote panel) wins.
if [ ! -f "$AGENT_CONF" ]; then
	mkdir -p "$ROOT/etc/agent"
	umask 077
	cat >"$AGENT_CONF" <<EOF
data_dir: "$ROOT"
server: "ws://127.0.0.1:$port/agent"
site:
  site_conf_dir: "$ROOT/state/site-conf"
  web_root: "$ROOT/www"
  log_dir: "$ROOT/log/sites"
  site_trash_dir: "$ROOT/state/site-trash"
  cert_dir: "$ROOT/state/certs"
  acme_root: "$ROOT/state/acme"
EOF
fi

saopanel $panel_args &
panel=$!
trap 'kill -TERM "$panel" "${agent:-0}" 2>/dev/null || true' TERM INT

# The panel mints the node token on startup; the agent cannot connect without it.
i=0
while [ ! -s "$TOKEN" ] && [ "$i" -lt 60 ]; do
	i=$((i + 1))
	sleep 0.5
done
if [ ! -s "$TOKEN" ]; then
	echo "entrypoint: the panel did not write $TOKEN" >&2
	kill -TERM "$panel" 2>/dev/null || true
	exit 1
fi

saopanel-agent -config "$AGENT_CONF" -token-file "$TOKEN" &
agent=$!

# One container, two processes: if either exits the container exits, and the
# restart policy brings the pair back together.
while kill -0 "$panel" 2>/dev/null && kill -0 "$agent" 2>/dev/null; do
	sleep 2
done
echo "entrypoint: a process exited; shutting the other down" >&2
kill -TERM "$panel" "$agent" 2>/dev/null || true
wait 2>/dev/null || true
exit 1
