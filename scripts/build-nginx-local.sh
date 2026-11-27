#!/bin/bash
# Build the static nginx on a machine with docker, write the manifest the release
# will carry, and serve the tarball on 127.0.0.1:9000 for the agent.
#   1. build the static nginx with the committed build.sh and the pinned digest
#   2. write the manifest that the release package will carry
#   3. serve the tarball on 127.0.0.1:9000 for the agent to fetch
# It leaves /root/evidence/fix.log and /root/saopanel-apps/dist/apps/nginx.yaml.
set -euo pipefail

DIGEST=sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc
EV=/root/evidence
mkdir -p "$EV"
exec >"$EV/fix.log" 2>&1

echo "=== host ==="
uname -a
systemctl --version | head -1
docker --version

echo
echo "=== rebuild nginx with the committed build.sh ==="
cd /root/saopanel-apps
rm -rf dist
ALPINE_IMAGE="alpine:3.20@${DIGEST}" TARGETARCH=amd64 BUILD=sao-r1 bash apps/nginx/build.sh
echo "build rc=$?"

echo
echo "=== artefact ==="
cd dist
ls -l
SIZE=$(stat -c%s nginx-1.31.9-sao-r1-linux-amd64.tar.gz)
SHA=$(sha256sum nginx-1.31.9-sao-r1-linux-amd64.tar.gz | cut -d' ' -f1)
echo "SIZE=$SIZE"
echo "SHA=$SHA"

echo
echo "=== package contents ==="
tar -tzf nginx-1.31.9-sao-r1-linux-amd64.tar.gz

echo
echo "=== nginx -V from the package ==="
rm -rf /tmp/ngxcheck && mkdir -p /tmp/ngxcheck
tar -xzf nginx-1.31.9-sao-r1-linux-amd64.tar.gz -C /tmp/ngxcheck
/tmp/ngxcheck/sbin/nginx -V 2>&1 | tr ' ' '\n' | grep -E 'http_v2|with-stream|realip|stub_status|gzip_static|with-http_ssl'
ldd /tmp/ngxcheck/sbin/nginx 2>&1 || true

echo
echo "=== manifest shipped in the release ==="
mkdir -p apps
cat >apps/nginx.yaml <<YAML
id: nginx
name: Nginx
version: 1.31.9
build: sao-r1
runtime: systemd
summary: static nginx, built on this host from the apps repo
install:
  type: tarball
  url: http://127.0.0.1:9000/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
  mirrors:
    - http://127.0.0.1:9000/mirror/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
  sha256: "$SHA"
  size: $SIZE
capabilities: [http_ssl, http_v2, realip, stub_status, gzip_static, stream]
services:
  - unit: saopanel-nginx
    ports: [80]
uninstall:
  remove:
    - /opt/saopanel/apps/nginx/1.31.9-sao-r1
    - /etc/systemd/system/saopanel-nginx.service
  keep:
    - /opt/saopanel/state/site-conf
    - /opt/saopanel/www
    - /opt/saopanel/state/certs
YAML
cat apps/nginx.yaml
echo "MANIFEST_DIR=/root/saopanel-apps/dist/apps"

echo
echo "=== local source for the agent ==="
if pgrep -f 'http.server 9000' >/dev/null; then
  echo "already serving"
else
  nohup setsid python3 -m http.server 9000 >/tmp/http9000.log 2>&1 </dev/null &
  sleep 2
fi
curl -sS -o /dev/null -w 'artifact over http: %{http_code} %{size_download} bytes\n' \
  http://127.0.0.1:9000/nginx-1.31.9-sao-r1-linux-amd64.tar.gz

echo
echo "=== fix script done $(date) ==="
