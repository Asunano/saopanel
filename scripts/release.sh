#!/usr/bin/env bash
#
# make release — cross-compile and package (06 §6):
#
#   dist/saopanel_<ver>_linux_amd64.tar.gz   (and arm64, armv7)
#   dist/SHA256SUMS
#   dist/SHA256SUMS.sig                     (Ed25519, base64)
#   dist/latest.txt + latest.txt.sig
#   dist/versions.json + versions.json.sig
#   dist/release-manifest.json
#   dist/release-pubkey.txt                 (base64 raw public key, when signed)
#   dist/install.sh + install.sh.sha256 + install.sh.sig
#
# A signed build rewrites deploy/install.sh's BUILTIN_RELEASE_PUBKEY assignment
# with this release's public key, so the published installer verifies release
# metadata even when the operator does not pass --pubkey.
#
# Each tarball is flat: saopanel, saopanel-agent, install.sh, sp,
# docker-data-root.sh, migrate-docker-data-root.sh, config.example.yaml,
# systemd/ — so `tar xzf` followed by `sudo bash install.sh --offline ./<pkg>`
# works exactly as documented.
#
# Signing is mandatory unless ALLOW_UNSIGNED=1 is set explicitly. Supply an
# unencrypted Ed25519 PKCS#8 key as SAOPANEL_RELEASE_SIGNING_KEY (path) or
# SAOPANEL_RELEASE_SIGNING_KEY_B64 (base64). The release fails if signing or
# self-verification fails. ALLOW_UNSIGNED is for local test builds only.
#
set -euo pipefail

VERSION=${VERSION:-0.1.0-dev}
COMMIT=${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo none)}
BUILD_TIME=${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
DIST=${DIST:-dist}
ARCHES=${ARCHES:-"amd64 arm64 armv7"}
GO=${GO:-go}
# PREBUILT_DIR points at a tree produced by a local cross-compile:
#
#   $PREBUILT_DIR/amd64/saopanel
#   $PREBUILT_DIR/amd64/saopanel-agent
#   $PREBUILT_DIR/arm64/...  $PREBUILT_DIR/armv7/...
#
# It is how "build on the dev machine, package/sign on the release host" works
# without rebuilding from source there. The binaries must already carry the
# -ldflags this release expects; verify_arch_binary still checks the ELF
# class/machine, GOOS/GOARCH and CGO_ENABLED=0.
PREBUILT_DIR=${PREBUILT_DIR:-}
ALLOW_UNSIGNED=${ALLOW_UNSIGNED:-0}
CHANNEL=${CHANNEL:-stable}
# GitHub is the default release host. The metadata points at this exact tag
# (versions.json must keep working after a newer release exists); install.sh
# points at "latest", so a downloaded installer always upgrades to the newest.
GITHUB_REPO=${GITHUB_REPO:-Asunano/saopanel}
# flat: <base>/<asset>          GitHub Releases upload assets (default)
# channel: <base>/<channel>/<asset>  a mirror built by scripts/mirror.sh
RELEASE_LAYOUT=${RELEASE_LAYOUT:-flat}
if [ -z "${RELEASE_BASE_URL:-}" ]; then
	RELEASE_BASE_URL="https://github.com/$GITHUB_REPO/releases/download/v${VERSION#v}"
	INSTALLER_BASE_URL=${INSTALLER_BASE_URL:-"https://github.com/$GITHUB_REPO/releases/latest/download"}
else
	RELEASE_BASE_URL=${RELEASE_BASE_URL%/}
	INSTALLER_BASE_URL=${INSTALLER_BASE_URL:-$RELEASE_BASE_URL}
fi
INSTALLER_BASE_URL=${INSTALLER_BASE_URL%/}
RELEASED_AT=${RELEASED_AT:-$BUILD_TIME}
RELEASE_NOTES=${RELEASE_NOTES:-}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

[[ $VERSION =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] ||
	{
		echo "release: invalid VERSION (letters, digits, . _ + - only): $VERSION" >&2
		exit 1
	}
[ "$VERSION" != latest ] ||
	{
		echo "release: VERSION must be a concrete version, not 'latest'" >&2
		exit 1
	}
[[ $COMMIT =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] ||
	{
		echo "release: invalid COMMIT (letters, digits, . _ - only): $COMMIT" >&2
		exit 1
	}
[[ $BUILD_TIME =~ ^[A-Za-z0-9][A-Za-z0-9.:+_-]*$ ]] ||
	{
		echo "release: invalid BUILD_TIME (expected RFC3339-like, no spaces): $BUILD_TIME" >&2
		exit 1
	}
case "$ALLOW_UNSIGNED" in
0) ALLOW_UNSIGNED=0 ;;
1) ALLOW_UNSIGNED=1 ;;
*) echo "release: ALLOW_UNSIGNED must be 1 or unset" >&2; exit 1 ;;
esac

case "$CHANNEL" in
stable | beta) ;;
*)
	echo "release: CHANNEL must be stable or beta" >&2
	exit 1
	;;
esac
case "$RELEASE_LAYOUT" in
channel | flat) ;;
*)
	echo "release: RELEASE_LAYOUT must be channel or flat" >&2
	exit 1
	;;
esac
for base in "$RELEASE_BASE_URL" "$INSTALLER_BASE_URL"; do
	case "$base" in
	https://*) ;;
	http://127.0.0.1* | http://localhost*) ;;
	*)
		echo "release: release/installer base must be https (loopback http is allowed for tests): $base" >&2
		exit 1
		;;
	esac
done

signing_key_set=false
[ -n "${SAOPANEL_RELEASE_SIGNING_KEY:-}" ] && signing_key_set=true
[ -n "${SAOPANEL_RELEASE_SIGNING_KEY_B64:-}" ] && signing_key_set=true
if [ -n "${SAOPANEL_RELEASE_SIGNING_KEY:-}" ] &&
	[ -n "${SAOPANEL_RELEASE_SIGNING_KEY_B64:-}" ]; then
	echo "release: set only one of SAOPANEL_RELEASE_SIGNING_KEY and SAOPANEL_RELEASE_SIGNING_KEY_B64" >&2
	exit 1
fi
if ! $signing_key_set && [ "$ALLOW_UNSIGNED" != 1 ]; then
	cat >&2 <<'EOF'
release: no release signing key.
  Set SAOPANEL_RELEASE_SIGNING_KEY=/secure/ed25519-pkcs8.pem
  (or SAOPANEL_RELEASE_SIGNING_KEY_B64=<base64 of that key>).
  An unsigned local test build requires ALLOW_UNSIGNED=1 and must not be
  published as a release.
EOF
	exit 1
fi
if $signing_key_set; then
	command -v openssl >/dev/null 2>&1 ||
		{
			echo "release: openssl is required to sign SHA256SUMS and latest.txt" >&2
			exit 1
		}
fi

if [ -n "$PREBUILT_DIR" ]; then
	[ -d "$PREBUILT_DIR" ] ||
		{ echo "release: PREBUILT_DIR is not a directory: $PREBUILT_DIR" >&2; exit 1; }
	for arch in $ARCHES; do
		for bin in saopanel saopanel-agent; do
			[ -x "$PREBUILT_DIR/$arch/$bin" ] ||
				{ echo "release: missing prebuilt binary: $PREBUILT_DIR/$arch/$bin" >&2; exit 1; }
		done
	done
fi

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

# A published install.sh carries the public key that matches the signing key.
# That makes signatures mandatory for a user who trusts this bootstrap, without
# asking them to paste a key. sign-release.sh derives the same raw 32-byte key
# later; doing it once here keeps both copies identical.
BUILTIN_PUBKEY=""
if $signing_key_set; then
	bash "$ROOT/scripts/sign-release.sh" --public-key-out "$WORK/release-pubkey.txt"
	BUILTIN_PUBKEY=$(tr -d '[:space:]' <"$WORK/release-pubkey.txt")
	[ -n "$BUILTIN_PUBKEY" ] || {
		echo "release: sign-release.sh did not produce a public key" >&2
		exit 1
	}
fi

# pin_installer rewrites the two one-line injection points in install.sh:
#
#   BUILTIN_RELEASE_BASE_URL  where this installer downloads packages from
#   BUILTIN_RELEASE_PUBKEY    the trust anchor for signed releases
#
# The base is always pinned, so a script fetched from a GitHub release installs
# that release instead of an unrelated mirror. The key is pinned only for a
# signed build; an unsigned build keeps the empty assignment and the installer
# prints its UNSIGNED warning. Missing injection points fail the release.
pin_installer() {
	local src=$1 dest=$2 mode=$3 staging="$2.stage"
	awk -v base="$INSTALLER_BASE_URL" '
		/^BUILTIN_RELEASE_BASE_URL=/ {
			print "BUILTIN_RELEASE_BASE_URL=\"" base "\""
			replaced = 1
			next
		}
		{ print }
		END { if (replaced != 1) exit 3 }
	' "$src" >"$staging" || {
		rm -f "$staging"
		echo "release: install.sh has no BUILTIN_RELEASE_BASE_URL injection point" >&2
		exit 1
	}
	if [ -n "$BUILTIN_PUBKEY" ]; then
		awk -v key="$BUILTIN_PUBKEY" '
			/^BUILTIN_RELEASE_PUBKEY=/ {
				print "BUILTIN_RELEASE_PUBKEY=\"" key "\""
				replaced = 1
				next
			}
			{ print }
			END { if (replaced != 1) exit 3 }
		' "$staging" >"$dest" || {
			rm -f "$staging" "$dest"
			echo "release: install.sh has no BUILTIN_RELEASE_PUBKEY injection point" >&2
			exit 1
		}
		rm -f "$staging"
	else
		mv "$staging" "$dest"
	fi
	chmod "$mode" "$dest"
	grep -qxF "BUILTIN_RELEASE_BASE_URL=\"$INSTALLER_BASE_URL\"" "$dest" || {
		echo "release: failed to pin the release base URL in $dest" >&2
		exit 1
	}
	if [ -n "$BUILTIN_PUBKEY" ]; then
		grep -qxF "BUILTIN_RELEASE_PUBKEY=\"$BUILTIN_PUBKEY\"" "$dest" || {
			echo "release: failed to pin the release public key in $dest" >&2
			exit 1
		}
	fi
}

goarch_of() {
	case "$1" in
	amd64) echo amd64 ;;
	arm64) echo arm64 ;;
	armv7) echo arm ;;
	*) echo "release: unknown arch $1" >&2; exit 1 ;;
	esac
}

json_escape() {
	printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/	/\\t/g' | tr '\n' ' '
}

# verify_arch_binary fails a release when a product is not the ELF the arch
# name promises. This is a format/build-info check only: arm64/armv7 are not
# executed here and this is not a substitute for a real-device smoke test.
verify_arch_binary() {
	local file=$1 arch=$2 expected_goarch expected_class expected_machine
	local magic class machine info
	[ -s "$file" ] || {
		echo "release: missing or empty binary: $file" >&2
		exit 1
	}
	case "$arch" in
	amd64)
		expected_goarch=amd64
		expected_class=2
		expected_machine=62
		;;
	arm64)
		expected_goarch=arm64
		expected_class=2
		expected_machine=183
		;;
	armv7)
		expected_goarch=arm
		expected_class=1
		expected_machine=40
		;;
	*)
		echo "release: unknown arch for verification: $arch" >&2
		exit 1
		;;
	esac

	magic=$(od -An -tx1 -N4 "$file" | tr -d ' \n')
	[ "$magic" = "7f454c46" ] || {
		echo "release: $file is not an ELF binary ($arch)" >&2
		exit 1
	}
	class=$(od -An -tu1 -j4 -N1 "$file" | awk '{print $1}')
	machine=$(od -An -tu1 -j18 -N2 "$file" | awk '{print $1 + 256 * $2}')
	[ "$class" -eq "$expected_class" ] || {
		echo "release: $file has ELF class $class, want $expected_class ($arch)" >&2
		exit 1
	}
	[ "$machine" -eq "$expected_machine" ] || {
		echo "release: $file has ELF machine $machine, want $expected_machine ($arch)" >&2
		exit 1
	}

	info=$("$GO" version -m "$file" 2>/dev/null) || {
		echo "release: cannot read Go build info from $file" >&2
		exit 1
	}
	printf '%s\n' "$info" | grep -Eq "(^|[[:space:]])GOOS=linux([[:space:]]|$)" || {
		echo "release: $file was not built for GOOS=linux" >&2
		exit 1
	}
	printf '%s\n' "$info" | grep -Eq "(^|[[:space:]])GOARCH=${expected_goarch}([[:space:]]|$)" || {
		echo "release: $file was not built for GOARCH=$expected_goarch ($arch)" >&2
		exit 1
	}
	printf '%s\n' "$info" | grep -Eq "(^|[[:space:]])CGO_ENABLED=0([[:space:]]|$)" || {
		echo "release: $file was not built with CGO_ENABLED=0" >&2
		exit 1
	}
	if [ "$arch" = armv7 ]; then
		printf '%s\n' "$info" | grep -Eq "(^|[[:space:]])GOARM=7([[:space:]]|$)" || {
			echo "release: $file was not built with GOARM=7 (armv7)" >&2
			exit 1
		}
	fi
	echo "   verify: $arch ELF class=$class machine=$machine GOARCH=$expected_goarch"
}

for arch in $ARCHES; do
	goarch=$(goarch_of "$arch")
	stage="$WORK/$arch"
	mkdir -p "$stage/systemd" "$stage/share/apps"

	echo ">> [$arch] build"
	if [ -n "$PREBUILT_DIR" ]; then
		echo "   prebuilt: $PREBUILT_DIR/$arch"
		install -m 0755 "$PREBUILT_DIR/$arch/saopanel" "$stage/saopanel"
		install -m 0755 "$PREBUILT_DIR/$arch/saopanel-agent" "$stage/saopanel-agent"
	else
		# CGO off + trimpath: static, reproducible-ish, runs on any glibc/musl box.
		CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM=7 \
			"$GO" build -trimpath -buildvcs=false \
			-ldflags "-s -w -X main.Version=$VERSION -X main.Commit=$COMMIT -X main.BuildTime=$BUILD_TIME" \
			-o "$stage/saopanel" ./cmd/saopanel
		CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM=7 \
			"$GO" build -trimpath -buildvcs=false \
			-ldflags "-s -w -X main.Version=$VERSION -X main.Commit=$COMMIT -X main.BuildTime=$BUILD_TIME" \
			-o "$stage/saopanel-agent" ./cmd/agent
	fi

	verify_arch_binary "$stage/saopanel" "$arch"
	verify_arch_binary "$stage/saopanel-agent" "$arch"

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

	pin_installer deploy/install.sh "$stage/install.sh" 0755
	install -m 0755 deploy/sp.sh "$stage/sp"
	install -m 0755 deploy/docker-data-root.sh "$stage/docker-data-root.sh"
	install -m 0755 deploy/migrate-docker-data-root.sh "$stage/migrate-docker-data-root.sh"
	install -m 0644 deploy/config.example.yaml "$stage/config.example.yaml"
	install -m 0644 deploy/systemd/*.service "$stage/systemd/"
	printf '%s\n' "$VERSION" >"$stage/VERSION"

	# The agent binary is armv7-compatible only when built with GOARM=7; drop the
	# 5th argument for other arches (Go ignores it there, but keep it explicit).
	name="saopanel_${VERSION}_linux_${arch}.tar.gz"
	tar -C "$stage" -czf "$DIST/$name" --owner=0 --group=0 --numeric-owner \
		saopanel saopanel-agent install.sh sp docker-data-root.sh \
		migrate-docker-data-root.sh config.example.yaml VERSION systemd share
	echo "   $DIST/$name"
done

pin_installer deploy/install.sh "$DIST/install.sh" 0644

# SHA256SUMS lists the packages; the standalone installer gets its own sidecar
# because it is fetched on its own (06 §3.1).
(cd "$DIST" && sha256sum *.tar.gz >SHA256SUMS)
(cd "$DIST" && sha256sum install.sh >install.sh.sha256)
printf '%s\n' "$VERSION" >"$DIST/latest.txt"

# versions.json is the signed channel feed the panel checks (06 §5.1). The
# url is the public location of the package, not a local path.
version_arch_json=""
for arch in $ARCHES; do
	name="saopanel_${VERSION}_linux_${arch}.tar.gz"
	sha=$(sha256sum "$DIST/$name" | awk '{print $1}')
	if [ "$RELEASE_LAYOUT" = flat ]; then
		url="$RELEASE_BASE_URL/$name"
	else
		url="$RELEASE_BASE_URL/$CHANNEL/$name"
	fi
	[ "$version_arch_json" ] && version_arch_json="$version_arch_json,"
	version_arch_json="$version_arch_json
        \"$(json_escape "$arch")\": {\"sha256\": \"$sha\", \"url\": \"$(json_escape "$url")\"}"
done
cat >"$DIST/versions.json" <<EOF
{
  "version": 1,
  "generated_at": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "channel": "$CHANNEL",
  "versions": [
    {
      "version": "$(json_escape "$VERSION")",
      "released_at": "$(json_escape "$RELEASED_AT")",
      "notes": "$(json_escape "$RELEASE_NOTES")",
      "arch": {$version_arch_json
      }
    }
  ]
}
EOF
chmod 0644 "$DIST/versions.json"

SIGNED=false
if $signing_key_set; then
	echo
	echo ">> sign (Ed25519)"
	bash "$ROOT/scripts/sign-release.sh" \
		--public-key-out "$DIST/release-pubkey.txt" \
		"$DIST/SHA256SUMS" "$DIST/latest.txt" "$DIST/versions.json" "$DIST/install.sh"
	SIGNED=true
else
	warn_unsigned="warning: ALLOW_UNSIGNED=1: this release has no SHA256SUMS.sig or latest.txt.sig; do not publish it as a trusted release"
	echo "$warn_unsigned" >&2
fi

# This manifest is an inventory for operators and mirrors. It is deliberately
# not what the installer trusts: the installer verifies latest.txt and
# SHA256SUMS signatures, then a package hash from the signed SHA256SUMS.
sums_sha=$(sha256sum "$DIST/SHA256SUMS" | awk '{print $1}')
latest_sha=$(sha256sum "$DIST/latest.txt" | awk '{print $1}')
versions_sha=$(sha256sum "$DIST/versions.json" | awk '{print $1}')
arch_json=""
package_json=""
for arch in $ARCHES; do
	name="saopanel_${VERSION}_linux_${arch}.tar.gz"
	sha=$(sha256sum "$DIST/$name" | awk '{print $1}')
	[ "$arch_json" ] && arch_json="$arch_json, "
	arch_json="${arch_json}\"$(json_escape "$arch")\""
	[ "$package_json" ] && package_json="$package_json,"
	package_json="${package_json}
    {\"arch\": \"$(json_escape "$arch")\", \"file\": \"$(json_escape "$name")\", \"sha256\": \"$sha\"}"
done
if $SIGNED; then
	signatures_json='{
    "installer": "install.sh.sig",
    "latest": "latest.txt.sig",
    "sha256sums": "SHA256SUMS.sig",
    "versions": "versions.json.sig"
  }'
	public_key_json='"release-pubkey.txt"'
else
	signatures_json='null'
	public_key_json='null'
fi
cat >"$DIST/release-manifest.json" <<EOF
{
  "format": 1,
  "version": "$(json_escape "$VERSION")",
  "commit": "$(json_escape "$COMMIT")",
  "build_time": "$(json_escape "$BUILD_TIME")",
  "layout": "$RELEASE_LAYOUT",
  "base_url": "$(json_escape "$RELEASE_BASE_URL")",
  "architectures": [$arch_json],
  "signed": $SIGNED,
  "public_key_file": $public_key_json,
  "packages": [$package_json
  ],
  "metadata": {
    "latest": {"file": "latest.txt", "sha256": "$latest_sha"},
    "sha256sums": {"file": "SHA256SUMS", "sha256": "$sums_sha"},
    "versions": {"file": "versions.json", "sha256": "$versions_sha"}
  },
  "signatures": $signatures_json
}
EOF
chmod 0644 "$DIST/release-manifest.json"

echo
echo ">> $DIST"
ls -lh "$DIST" | awk 'NR > 1 {printf "   %-46s %s\n", $9, $5}'
echo
cat "$DIST/SHA256SUMS"
