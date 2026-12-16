#!/usr/bin/env bash
# Dual-agent smoke: one panel container, the built-in agent, plus a second
# agent process in the same container. The point is the panel's multi-node
# registry and per-node BFF routing, not host isolation: both agents see the
# same container kernel.
set -eu
BASE_URL=${BASE_URL:-http://127.0.0.1:18082}
IMAGE=${IMAGE:-saopanel:formal}
CONTAINER=${CONTAINER:-p4e-dual2}
VOLUME=${VOLUME:-p4e-dual2-root}
ADMIN_PASS=${ADMIN_PASS:-Dual-pass-123}
JAR=$(mktemp)
trap 'rm -f "$JAR"' EXIT

curl -fsS "$BASE_URL/healthz" >/dev/null
curl -sS -c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session" >/dev/null
csrf=$(awk '$6=="saopanel_csrf"{print $7}' "$JAR")
if [ -n "$csrf" ]; then
  curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/setup" >/dev/null || true
fi
csrf=$(awk '$6=="saopanel_csrf"{print $7}' "$JAR")
curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/login" >/dev/null
docker exec "$CONTAINER" sh -c 'mkdir -p /opt/agent2/etc/agent /opt/agent2/state/site-conf /opt/agent2/state/site-trash /opt/agent2/state/certs /opt/agent2/state/acme /opt/agent2/www /opt/agent2/log/sites
cat >/opt/agent2/etc/agent/agent.yaml <<YAML
data_dir: /opt/agent2
server: ws://127.0.0.1:8080/agent
agent:
  api:
    listen: 127.0.0.1:7444
    token_file: /opt/saopanel/etc/agent/api.token
site:
  site_conf_dir: /opt/agent2/state/site-conf
  web_root: /opt/agent2/www
  log_dir: /opt/agent2/log/sites
  site_trash_dir: /opt/agent2/state/site-trash
  cert_dir: /opt/agent2/state/certs
  acme_root: /opt/agent2/state/acme
YAML
chmod 0600 /opt/agent2/etc/agent/agent.yaml'
docker exec -d "$CONTAINER" env -u SAOPANEL_ROOT saopanel-agent -config /opt/agent2/etc/agent/agent.yaml -token-file /opt/saopanel/state/node.token
for _ in $(seq 1 30); do
  n=$(curl -sS -b "$JAR" "$BASE_URL/api/nodes" | jq '.nodes|length')
  [ "$n" -ge 2 ] && break
  sleep 1
done
[ "${n:-0}" -ge 2 ] || { echo "FAIL nodes=$n"; exit 1; }
ids=$(curl -sS -b "$JAR" "$BASE_URL/api/nodes" | jq -r '.nodes[].id')
for id in $ids; do
  curl -fsS -b "$JAR" "$BASE_URL/api/nodes/$id/inventory" >/dev/null
  curl -fsS -b "$JAR" "$BASE_URL/api/nodes/$id/v1/processes?limit=2" >/dev/null
  echo "PASS node $id inventory/processes"
done
echo "PASS nodes=$n"
