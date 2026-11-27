#!/usr/bin/env bash
#
# make release — cross-compile and package (06 §6):
#
#   dist/saopanel_<ver>_linux_amd64.tar.gz   (and arm64, armv7)
#   dist/SHA256SUMS
#   dist/install.sh + dist/install.sh.sha256 (what get.saopanel.com serves)
#
# Each tarball is flat: saopanel, saopanel-agent, install.sh, config.example.yaml,
# systemd/ — so `tar xzf` followed by `sudo bash install.sh --offline ./<pkg>`
# works exactly as documented.
#
set -euo pipefail

VERSION=${VERSION:-0.1.0-dev}
COMMIT=${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo none)}
BUILD_TIME=${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
DIST=${DIST:-dist}
ARCHES=${ARCHES:-"amd64 arm64 armv7"}
GO=${GO:-go}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

[ -f web/dist/index.html ] || {
	echo "release: web/dist/index.html is missing; run 'make web' first (it is committed)" >&2
	exit 1
}

# App manifests come from the saopanel-apps release, not from this repo. They are
# read by the panel's own loader before they are packaged: a manifest the panel
# refuses is a store card whose install fails before it downloads anything, and
# finding that out here costs one command instead of a release.
APPS_DIR=${APPS_MANIFEST_DIR:-../saopanel-apps/dist/apps}
if ls "$APPS_DIR"/*.yaml >/dev/null 2>&1; then
	"$GO" run ./internal/tools/manifestcheck "$APPS_DIR" || {
		echo "release: the manifests in $APPS_DIR do not load (see above)" >&2
		exit 1
	}
fi

rm -rf "$DIST"
mkdir -p "$DIST"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

goarch_of() {
	case "$1" in
	amd64) echo amd64 ;;
	arm64) echo arm64 ;;
	armv7) echo arm ;;
	*) echo "release: unknown arch $1" >&2; exit 1 ;;
	esac
}

for arch in $ARCHES; do
	goarch=$(goarch_of "$arch")
	stage="$WORK/$arch"
	mkdir -p "$stage/systemd" "$stage/share/apps"

	echo ">> [$arch] build"
	# CGO off + trimpath: static, reproducible-ish, runs on any glibc/musl box.
	CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM=7 \
		"$GO" build -trimpath -buildvcs=false \
		-ldflags "-s -w -X main.Version=$VERSION -X main.Commit=$COMMIT -X main.BuildTime=$BUILD_TIME" \
		-o "$stage/saopanel" ./cmd/saopanel
	CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM=7 \
		"$GO" build -trimpath -buildvcs=false \
		-ldflags "-s -w -X main.Version=$VERSION -X main.Commit=$COMMIT -X main.BuildTime=$BUILD_TIME" \
		-o "$stage/saopanel-agent" ./cmd/agent

	# App manifests come from the saopanel-apps release, not from this repo: the
	# panel reads them and never writes them, so they have to arrive with the
	# package and land in /opt/saopanel/share/manifests (root:root 0644).
	# APPS_MANIFEST_DIR points at a checked-out apps tree (or its dist/apps).
	app_manifests=$(ls "${APPS_MANIFEST_DIR:-../saopanel-apps/dist/apps}"/*.yaml 2>/dev/null || true)
	if [ -n "$app_manifests" ]; then
		for f in $app_manifests; do
			install -m 0644 "$f" "$stage/share/apps/$(basename "$f")"
			echo "   manifest: $(basename "$f")"
		done
	else
		echo "   manifest: none (set APPS_MANIFEST_DIR; the store will be empty)"
	fi

	install -m 0755 deploy/install.sh "$stage/install.sh"
	install -m 0644 deploy/config.example.yaml "$stage/config.example.yaml"
	install -m 0644 deploy/systemd/*.service "$stage/systemd/"
	printf '%s\n' "$VERSION" >"$stage/VERSION"

	# The agent binary is armv7-compatible only when built with GOARM=7; drop the
	# 5th argument for other arches (Go ignores it there, but keep it explicit).
	name="saopanel_${VERSION}_linux_${arch}.tar.gz"
	tar -C "$stage" -czf "$DIST/$name" --owner=0 --group=0 --numeric-owner \
		saopanel saopanel-agent install.sh config.example.yaml VERSION systemd share
	echo "   $DIST/$name"
done

cp deploy/install.sh "$DIST/install.sh"
chmod 0644 "$DIST/install.sh"

# SHA256SUMS lists the packages; the standalone installer gets its own sidecar
# because it is fetched on its own (06 §3.1).
(cd "$DIST" && sha256sum *.tar.gz >SHA256SUMS)
(cd "$DIST" && sha256sum install.sh >install.sh.sha256)

echo
echo ">> $DIST"
ls -lh "$DIST" | awk 'NR > 1 {printf "   %-46s %s\n", $9, $5}'
echo
cat "$DIST/SHA256SUMS"
