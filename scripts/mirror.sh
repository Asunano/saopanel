#!/usr/bin/env bash
#
# Build a static install mirror:
#
#   dist/mirror/install.sh
#   dist/mirror/install.sh.sha256
#   dist/mirror/stable/latest.txt
#   dist/mirror/stable/latest.txt.sig
#   dist/mirror/stable/saopanel_<version>_linux_<arch>.tar.gz
#   dist/mirror/stable/SHA256SUMS
#   dist/mirror/stable/SHA256SUMS.sig
#   dist/mirror/stable/release-manifest.json
#   dist/mirror/stable/release-pubkey.txt
#
# Serve dist/mirror/ over HTTPS and use:
#
#   BASE=https://<host>/saopanel
#   if [ -f /usr/bin/curl ]; then curl -sSO "$BASE/install.sh"; else wget -O install.sh "$BASE/install.sh"; fi
#   sudo SAOPANEL_BASE_URL="$BASE" SAOPANEL_RELEASE_PUBKEY="<pinned-key>" bash install.sh --tiny
#
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

VERSION=${VERSION:-0.1.0-dev}
DIST=${DIST:-dist}
ALLOW_UNSIGNED=${ALLOW_UNSIGNED:-0}
CHANNEL=${CHANNEL:-stable}
MIRROR="$DIST/mirror"

case "$CHANNEL" in
stable | beta) ;;
*)
	echo "mirror: CHANNEL must be stable or beta" >&2
	exit 1
	;;
esac

VERSION="$VERSION" DIST="$DIST" CHANNEL="$CHANNEL" bash "$ROOT/scripts/release.sh"

rm -rf "$MIRROR"
CHANNEL_DIR="$MIRROR/$CHANNEL"
mkdir -p "$CHANNEL_DIR"

cp deploy/install.sh "$MIRROR/install.sh"
cp "$DIST/install.sh.sha256" "$MIRROR/install.sh.sha256"
cp "$DIST"/saopanel_"$VERSION"_linux_*.tar.gz "$CHANNEL_DIR/"
cp "$DIST/SHA256SUMS" "$CHANNEL_DIR/"
cp "$DIST/latest.txt" "$CHANNEL_DIR/latest.txt"
cp "$DIST/versions.json" "$CHANNEL_DIR/versions.json"
[ "$(cat "$CHANNEL_DIR/latest.txt")" = "$VERSION" ] ||
	{
		echo "mirror: release latest.txt does not contain VERSION=$VERSION" >&2
		exit 1
	}

if [ -f "$DIST/SHA256SUMS.sig" ] && [ -f "$DIST/latest.txt.sig" ]; then
	[ -f "$DIST/versions.json.sig" ] ||
		{
			echo "mirror: versions.json.sig is missing; refusing to publish" >&2
			exit 1
		}
	cp "$DIST/SHA256SUMS.sig" "$DIST/latest.txt.sig" "$DIST/versions.json.sig" "$CHANNEL_DIR/"
	cp "$DIST/release-pubkey.txt" "$DIST/release-manifest.json" "$CHANNEL_DIR/"
else
	if [ "$ALLOW_UNSIGNED" = 1 ]; then
		echo "mirror: warning: unsigned release (ALLOW_UNSIGNED=1); no .sig files in the mirror" >&2
	else
		echo "mirror: release signatures are missing; refusing to publish an unsigned mirror" >&2
		exit 1
	fi
fi

echo
echo "mirror ready: $MIRROR"
find "$MIRROR" -type f | sort | sed "s#^$MIRROR/#  #"
