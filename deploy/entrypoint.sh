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
	exec setpriv --reuid=saopanel --regid=saopanel --init-groups \
		--inh-caps +net_bind_service --ambient-caps +net_bind_service \
		--bounding-set +net_bind_service saopanel $panel_args
fi

# The share and manifests slots are where the app store reads from; a container
# gets them from a mounted volume, but the directory has to exist.
mkdir -p "$ROOT/share/manifests" "$ROOT/state/site-conf" "$ROOT/state/site-trash" \
	"$ROOT/state/certs" "$ROOT/state/acme" "$ROOT/state/backups" "$ROOT/state/snapshots" \
	"$ROOT/state/work" "$ROOT/log/sites" "$ROOT/log/apps" "$ROOT/data" "$ROOT/apps" "$ROOT/www"

# Older containers stored database DSN secrets directly under <root>/secrets.
# The layout owns <root>/state/secrets. Copy only when the new directory has no
# files, and never overwrite a secret that already exists there.
legacy_secrets="$ROOT/secrets/databases"
state_secrets="$ROOT/state/secrets/databases"
if [ -d "$legacy_secrets" ] && { [ ! -d "$state_secrets" ] || [ -z "$(ls -A "$state_secrets" 2>/dev/null)" ]; }; then
	mkdir -p "$state_secrets"
	for secret in "$legacy_secrets"/*; do
		[ -e "$secret" ] || continue
		[ -e "$state_secrets/${secret##*/}" ] && continue
		cp -a "$secret" "$state_secrets/"
	done
fi

# The panel runs as saopanel, the agent as root. State belongs to the panel;
# the agent can still read it as root. This also repairs volumes created by the
# older all-root container without deleting anything.
chown -R saopanel:saopanel "$ROOT/state" 2>/dev/null || true
if [ -f "$PANEL_CONF" ]; then
	chown saopanel:saopanel "$PANEL_CONF" 2>/dev/null || true
	chmod 0600 "$PANEL_CONF" 2>/dev/null || true
fi

# The panel reads the agent's api.token and creates its approval public key in
# etc/agent, while the agent (root) owns both the token and agent.yaml: the
# directory is group-writable and the files are not. 1770 root:saopanel — the
# panel is not given the directory, only the group, and the sticky bit stops
# that group from renaming or unlinking the root-owned files it cannot write
# (a group-writable directory without it would let the panel swap agent.yaml
# or token for its own). install.sh does the same on a host (path-model §4); a
# container has no installer, so the image does it here before either process
# starts. The agent re-applies the file modes itself when it loads the token,
# which is what repairs an older volume.
mkdir -p "$ROOT/etc/agent"
chown root:saopanel "$ROOT/etc/agent" 2>/dev/null || true
chmod 1770 "$ROOT/etc/agent" 2>/dev/null || true
# A volume that ran the pre-fix workaround (the whole directory handed to the
# panel) has the agent's config owned by the panel, which would let it rewrite
# where the node dials. The config stays root-owned 0600 like the credentials
# next to it; the token file is root-owned by construction and the agent repairs
# its mode when it loads it.
[ -f "$AGENT_CONF" ] && chown root:root "$AGENT_CONF" 2>/dev/null || true
[ -f "$AGENT_CONF" ] && chmod 0600 "$AGENT_CONF" 2>/dev/null || true

# systemd creates RuntimeDirectory= per unit; a direct-run app has no systemd, so
# the shared socket directories are the image's job. php-fpm binds
# /run/saopanel/php/php-fpm83.sock and refuses to start if the directory is
# missing or not writable by its account. The database directories are group
# 0770 with saopanel-db: the server owns the socket, the panel (root here) and
# any process the panel starts as a group member can reach it.
for d in /run/saopanel/php /run/saopanel/mariadb /run/saopanel/postgresql /run/saopanel/redis; do
	mkdir -p "$d"
done
mkdir -p /run/saopanel/apps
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

# Site logs are written by nginx, which runs as the service account, not root.
# install.sh hands log/ and log/sites to that account; a container has no
# install.sh, so do the same here. The --prepare pass also repairs old files,
# but nginx starts before the next site save can run.
chown saopanel:www-php "$ROOT/log" 2>/dev/null || true
chown saopanel:saopanel "$ROOT/log/sites" 2>/dev/null || true
chown -R saopanel:saopanel "$ROOT/log/sites" 2>/dev/null || true
chmod 0750 "$ROOT/log" "$ROOT/log/sites" 2>/dev/null || true

chown -R www-php:www-php /run/saopanel/php 2>/dev/null || true
chown -R mysql:saopanel-db /run/saopanel/mariadb 2>/dev/null || true
chown -R postgres:saopanel-db /run/saopanel/postgresql 2>/dev/null || true
chown -R redis:saopanel-db /run/saopanel/redis 2>/dev/null || true
chown saopanel:saopanel /run/saopanel/apps 2>/dev/null || true
chmod 0770 /run/saopanel/mariadb /run/saopanel/postgresql 2>/dev/null || true
chmod 2770 /run/saopanel/redis 2>/dev/null || true
chmod 0755 /run/saopanel/apps 2>/dev/null || true

# Older images and volumes may predate the shared DB group. Keep the account
# contract idempotent; the unit/package socket group must be saopanel-db.
addgroup mysql saopanel-db 2>/dev/null || true
addgroup postgres saopanel-db 2>/dev/null || true

# The agent's config is generated once and kept: a deployment that mounts its own
# agent.yaml (a different node name, a remote panel) wins.
if [ ! -f "$AGENT_CONF" ]; then
	mkdir -p "$ROOT/etc/agent"
	(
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
	)
fi
# appinstall creates the app trees with explicit modes; keep the panel and
# agent themselves at the normal container umask after the secret config write.
umask 022

setpriv --reuid=saopanel --regid=saopanel --init-groups \
	--inh-caps +net_bind_service --ambient-caps +net_bind_service \
	--bounding-set +net_bind_service saopanel $panel_args &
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
