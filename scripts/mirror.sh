#!/usr/bin/env bash
#
# Build a static install mirror:
#
#   dist/mirror/install.sh
#   dist/mirror/stable/latest.txt
#   dist/mirror/stable/saopanel_<version>_linux_<arch>.tar.gz
#   dist/mirror/stable/SHA256SUMS
#
# Serve dist/mirror/ over HTTPS and use:
#
#   BASE=https://<host>/saopanel
#   if [ -f /usr/bin/curl ]; then curl -sSO "$BASE/install.sh"; else wget -O install.sh "$BASE/install.sh"; fi
#   sudo SAOPANEL_BASE_URL="$BASE" bash install.sh --tiny
#
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

VERSION=${VERSION:-0.1.0-dev}
DIST=${DIST:-dist}
MIRROR="$DIST/mirror"

make release VERSION="$VERSION" DIST="$DIST"

rm -rf "$MIRROR"
mkdir -p "$MIRROR/stable"

cp deploy/install.sh "$MIRROR/install.sh"
cp "$DIST"/saopanel_"$VERSION"_linux_*.tar.gz "$MIRROR/stable/"
cp "$DIST/SHA256SUMS" "$MIRROR/stable/"
printf '%s\n' "$VERSION" >"$MIRROR/stable/latest.txt"

echo
echo "mirror ready: $MIRROR"
find "$MIRROR" -type f | sort | sed "s#^$MIRROR/#  #"
