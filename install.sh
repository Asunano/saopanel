#!/usr/bin/env bash
#
# saopanel one-command installer.
#
# Runs from a source checkout, or standalone with a release package:
#
#   sudo bash install.sh
#   sudo bash install.sh --package ./saopanel_0.1.0_linux_amd64.tar.gz
#   sudo bash install.sh --package https://example.com/saopanel_...tar.gz \
#     --sha256 <hex>
#   sudo bash install.sh --base-url https://example.com/saopanel
#   sudo bash install.sh --from-source
#
# Memory profile (standard / tiny) is switched in the panel settings after
# install: Settings -> Panel -> Memory profile.
#
# This is a bootstrap. The actual install/upgrade/uninstall logic stays in
# deploy/install.sh, which is also shipped inside every release package.
#
# It installs only our own binaries (saopanel and/or saopanel-agent). It does
# not install Nginx / PHP / MySQL / Redis / Docker, and never changes SSH,
# firewall rules or crontab.
#
set -euo pipefail
umask 022

PROG=${0##*/}
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
TMP=""
PASS=()

PKG=""
PKG_SHA=""
BASE_URL=""
FROM_SOURCE=false
SOURCE_URL=""
DRY_RUN=false
UNINSTALL=false
WANT_VERSION="${SAOPANEL_VERSION:-0.1.0-dev}"
VERSION_SET=false
if [ -n "${SAOPANEL_VERSION:-}" ]; then
	VERSION_SET=true
fi

note() { printf '    %s\n' "$*"; }
die()  { printf 'error: %s\n' "$*" >&2; exit 1; }

cleanup() {
	if [ -n "$TMP" ] && [ -d "$TMP" ]; then
		rm -rf "$TMP"
	fi
}
trap cleanup EXIT

usage() {
	cat <<'EOF'
saopanel installer

usage: sudo bash install.sh [options] [installer options]

package source (pick one):
  (default)             use this checkout: build dist/ if needed, then install
  --package <path|url>  install a release package (https only for URLs)
  --sha256 <hex>        checksum for --package when no .sha256/SHA256SUMS exists
  --base-url <url>      HTTPS directory containing install.sh, the package and
                        SHA256SUMS (or latest.txt); package name is derived
  --from-source         download the source archive, build, then install
  --source-url <url>    source archive for --from-source

installer options (forwarded to deploy/install.sh):
  (--tiny 已移除：请在面板 设置 → 面板 → 内存档位 中切换)
  --port <n>            listen port
  --path <segment>      one-time entrance path
  --no-secret           disable the entrance gate
  --data <dir>          data directory
  --pubkey <base64>     release signing key (forwarded to deploy/install.sh)
  --pubkey-file <file>  read the same key from a file
  --proxy <url>         proxy for downloads inside the installer
  --mirror-mode <m>     package download policy: auto | direct | mirror
                        (forwarded to deploy/install.sh; default auto)
  --no-agent            control plane only
  --agent-only          node agent only
  --upgrade             idempotent upgrade
  --uninstall           remove binaries and units; keep data
  --purge               with --uninstall: also delete data
  --verbose             stream every command (default: steps and key facts)
  --no-clear            keep the install log instead of clearing before the summary
  --dry-run             print the plan, change nothing
  -h, --help            this text

environment:
  SAOPANEL_VERSION          version to build (default 0.1.0-dev)
  SAOPANEL_PKG_URL          same as --package <url>
  SAOPANEL_PKG_SHA256       same as --sha256 <hex>
  SAOPANEL_BASE_URL         same as --base-url <url>
  SAOPANEL_MIRROR_MODE      auto | direct | mirror (default auto)
  SAOPANEL_SOURCE_URL       same as --source-url <url>
  SAOPANEL_PROXY            proxy for package/source downloads
  GITHUB_TOKEN              bearer token for a private GitHub source archive
EOF
}

need_value() {
	[ $# -ge 2 ] || die "$1 needs a value (see --help)"
}

while [ $# -gt 0 ]; do
	case "$1" in
	--package) need_value "$@"; PKG=$2; shift 2 ;;
	--package=*) PKG=${1#*=}; shift ;;
	--sha256) need_value "$@"; PKG_SHA=$2; shift 2 ;;
	--sha256=*) PKG_SHA=${1#*=}; shift ;;
	--base-url) need_value "$@"; BASE_URL=$2; shift 2 ;;
	--base-url=*) BASE_URL=${1#*=}; shift ;;
	--from-source) FROM_SOURCE=true; shift ;;
	--tiny|--tiny=*) die "--tiny 已移除：请在面板 设置 → 面板 → 内存档位 中切换" ;;
	--source-url) need_value "$@"; SOURCE_URL=$2; shift 2 ;;
	--source-url=*) SOURCE_URL=${1#*=}; shift ;;
	--version) need_value "$@"; WANT_VERSION=$2; VERSION_SET=true; PASS+=("$1" "$2"); shift 2 ;;
	--version=*) WANT_VERSION=${1#*=}; VERSION_SET=true; PASS+=("$1"); shift ;;
	--uninstall) UNINSTALL=true; PASS+=("$1"); shift ;;
	--dry-run) DRY_RUN=true; PASS+=("$1"); shift ;;
	-h|--help) usage; exit 0 ;;
	*) PASS+=("$1"); shift ;;
	esac
done

PKG=${PKG:-${SAOPANEL_PKG_URL:-}}
PKG_SHA=${PKG_SHA:-${SAOPANEL_PKG_SHA256:-}}
BASE_URL=${BASE_URL:-${SAOPANEL_BASE_URL:-}}
SOURCE_URL=${SOURCE_URL:-${SAOPANEL_SOURCE_URL:-}}
PKG_SHA=$(printf '%s' "$PKG_SHA" | tr 'A-Z' 'a-z')
BASE_URL=${BASE_URL%/}

if [ -n "$BASE_URL" ]; then
	case "$BASE_URL" in
	https://*) ;;
	*) die "--base-url must be https:// (got: $BASE_URL)" ;;
	esac
	if ! $VERSION_SET; then
		WANT_VERSION=latest
	fi
fi

ARCH=$(uname -m 2>/dev/null || true)
case "$ARCH" in
x86_64|amd64) ARCH=amd64 ;;
aarch64|arm64) ARCH=arm64 ;;
armv7l|armv7|armhf) ARCH=armv7 ;;
*) die "unsupported architecture: ${ARCH:-unknown}" ;;
esac

TMP=$(mktemp -d)
TMP=${TMP%/}

fetch() {
	local url=$1 out=$2
	case "$url" in
	https://*) ;;
	*) die "refusing non-HTTPS download: $url" ;;
	esac
	if command -v curl >/dev/null 2>&1; then
		local args=(-fsSL --proto '=https' --proto-redir '=https' --tlsv1.2
			--connect-timeout 10 --retry 2 --retry-delay 2)
		if [ -n "${SAOPANEL_PROXY:-}" ]; then
			args+=(--proxy "$SAOPANEL_PROXY")
		fi
		case "$url" in
		*github.com*|*githubusercontent.com*)
			if [ -n "${GITHUB_TOKEN:-}" ]; then
				args+=(-H "Authorization: token $GITHUB_TOKEN")
			fi
			;;
		esac
		curl "${args[@]}" "$url" -o "$out" || die "download failed: $url"
		return 0
	fi
	if command -v wget >/dev/null 2>&1; then
		local wargs=(-q --https-only --timeout=10 --tries=2 -O "$out")
		if [ -n "${SAOPANEL_PROXY:-}" ]; then
			wargs+=(-e use_proxy=yes -e "https_proxy=$SAOPANEL_PROXY" -e "http_proxy=$SAOPANEL_PROXY")
		fi
		case "$url" in
		*github.com*|*githubusercontent.com*)
			if [ -n "${GITHUB_TOKEN:-}" ]; then
				wargs+=(--header "Authorization: token $GITHUB_TOKEN")
			fi
			;;
		esac
		wget "${wargs[@]}" "$url" || die "download failed: $url"
		return 0
	fi
	die "curl or wget is required for downloads"
}

try_fetch() {
	local url=$1 out=$2
	case "$url" in
	https://*) ;;
	*) return 1 ;;
	esac
	if command -v curl >/dev/null 2>&1; then
		local args=(-fsSL --proto '=https' --proto-redir '=https' --tlsv1.2
			--connect-timeout 10 --retry 1)
		if [ -n "${SAOPANEL_PROXY:-}" ]; then
			args+=(--proxy "$SAOPANEL_PROXY")
		fi
		case "$url" in
		*github.com*|*githubusercontent.com*)
			if [ -n "${GITHUB_TOKEN:-}" ]; then
				args+=(-H "Authorization: token $GITHUB_TOKEN")
			fi
			;;
		esac
		curl "${args[@]}" "$url" -o "$out" 2>/dev/null
		return $?
	fi
	if command -v wget >/dev/null 2>&1; then
		local wargs=(-q --https-only --timeout=10 --tries=1 -O "$out")
		if [ -n "${SAOPANEL_PROXY:-}" ]; then
			wargs+=(-e use_proxy=yes -e "https_proxy=$SAOPANEL_PROXY")
		fi
		case "$url" in
		*github.com*|*githubusercontent.com*)
			if [ -n "${GITHUB_TOKEN:-}" ]; then
				wargs+=(--header "Authorization: token $GITHUB_TOKEN")
			fi
			;;
		esac
		wget "${wargs[@]}" "$url" 2>/dev/null
		return $?
	fi
	return 1
}

sha_of() {
	sha256sum "$1" | awk '{print $1}'
}

write_sidecar() {
	local pkg=$1 sum=$2
	printf '%s  %s\n' "$sum" "$(basename "$pkg")" >"$pkg.sha256"
}

normalize_sidecar() {
	local pkg=$1 side=$2 sum
	sum=$(awk 'NR == 1 {print $1}' "$side")
	[ -n "$sum" ] || return 1
	write_sidecar "$pkg" "$sum"
}

verify_or_require() {
	local pkg=$1
	if [ -n "$PKG_SHA" ]; then
		local got
		got=$(sha_of "$pkg")
		[ "$got" = "$PKG_SHA" ] || die "sha256 mismatch: got $got, want $PKG_SHA"
		write_sidecar "$pkg" "$got"
		note "sha256  : ok"
		return 0
	fi
	if [ -f "$pkg.sha256" ] || [ -f "$(dirname "$pkg")/SHA256SUMS" ]; then
		return 0
	fi
	die "no checksum for $pkg; pass --sha256 or add a .sha256/SHA256SUMS sidecar"
}

prepare_local_package() {
	local pkg=$1
	[ -f "$pkg" ] || die "package not found: $pkg"
	pkg=$(readlink -f "$pkg")
	if [ -n "$PKG_SHA" ]; then
		local copy
		copy="$TMP/$(basename "$pkg")"
		cp -f "$pkg" "$copy"
		pkg=$copy
	fi
	PKG=$pkg
	verify_or_require "$PKG"
}

download_package() {
	local url=$1 base dir
	base=$(basename "${url%%\?*}")
	[ -n "$base" ] || base="saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz"
	note "package : $url"
	if $DRY_RUN; then
		note "[dry-run] would download and verify $base"
		PKG=""
		return 0
	fi
	fetch "$url" "$TMP/$base"
	PKG="$TMP/$base"
	if [ -n "$PKG_SHA" ]; then
		verify_or_require "$PKG"
		return 0
	fi
	if try_fetch "${url}.sha256" "$TMP/$base.sha256"; then
		normalize_sidecar "$PKG" "$TMP/$base.sha256" ||
			die "cannot read checksum from ${url}.sha256"
		note "sha256  : ok (sidecar)"
		return 0
	fi
	dir=${url%/*}
	if try_fetch "$dir/SHA256SUMS" "$TMP/SHA256SUMS"; then
		note "sha256  : sidecar SHA256SUMS"
		verify_or_require "$PKG"
		return 0
	fi
	verify_or_require "$PKG"
}

find_built_package() {
	local dir=$1
	local exact="$dir/dist/saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz"
	if [ -f "$exact" ]; then
		printf '%s\n' "$exact"
		return 0
	fi
	ls -t "$dir"/dist/saopanel_*_linux_"$ARCH".tar.gz 2>/dev/null | head -n 1 || true
}

build_local() {
	local dir=$1 pkg
	pkg=$(find_built_package "$dir")
	if [ -n "$pkg" ]; then
		PKG=$pkg
		note "package : $PKG"
		return 0
	fi
	if $DRY_RUN; then
		note "[dry-run] no package in $dir/dist; would run: ALLOW_UNSIGNED=1 make release VERSION=$WANT_VERSION (unsigned local build)"
		return 0
	fi
	command -v make >/dev/null 2>&1 || die "make is required to build a package (or pass --package <url>)"
	command -v go >/dev/null 2>&1 || die "Go 1.23+ is required to build a package (or pass --package <url>)"
	if [ -n "${SAOPANEL_RELEASE_SIGNING_KEY:-}" ] || [ -n "${SAOPANEL_RELEASE_SIGNING_KEY_B64:-}" ]; then
		note "build   : make release VERSION=$WANT_VERSION (signed)"
		(cd "$dir" && make release VERSION="$WANT_VERSION")
	else
		note "build   : make release VERSION=$WANT_VERSION (UNSIGNED local build)"
		note "warning : 本地未签名构建，不可用于生产或公开分发。"
		note "warning : local unsigned build; do not publish or use in production."
		(cd "$dir" && ALLOW_UNSIGNED=1 make release VERSION="$WANT_VERSION")
	fi
	pkg=$(find_built_package "$dir")
	[ -n "$pkg" ] || die "build finished but no package for linux/$ARCH was produced"
	PKG=$pkg
}

fetch_source() {
	local url=$1
	if $DRY_RUN; then
		note "[dry-run] would download source: $url"
		return 0
	fi
	note "source  : $url"
	case "$url" in
	https://*) fetch "$url" "$TMP/src.tar.gz" ;;
	*) cp -f "$url" "$TMP/src.tar.gz" || die "source archive not found: $url" ;;
	esac
	mkdir -p "$TMP/src"
	tar -xzf "$TMP/src.tar.gz" -C "$TMP/src" --strip-components=1 ||
		die "cannot unpack source archive"
}

installer_for_package() {
	local pkg=$1 dir
	dir="$TMP/unpack"
	mkdir -p "$dir"
	tar -xzf "$pkg" -C "$dir" || die "cannot unpack package: $pkg"
	[ -f "$dir/install.sh" ] || die "package has no install.sh: $pkg"
	printf '%s\n' "$dir/install.sh"
}

run_installer() {
	local installer=$1 pkg=$2
	local cmd=(bash "$installer")
	if [ -n "$pkg" ]; then
		cmd+=(--offline "$pkg")
	fi
	cmd+=("${PASS[@]}")
	if $DRY_RUN; then
		note "[dry-run] ${cmd[*]}"
		return 0
	fi
	"${cmd[@]}"
}

LOCAL_INSTALLER=""
if [ -f "$ROOT/deploy/install.sh" ]; then
	LOCAL_INSTALLER="$ROOT/deploy/install.sh"
fi

if $UNINSTALL && [ -n "$LOCAL_INSTALLER" ]; then
	run_installer "$LOCAL_INSTALLER" ""
	exit $?
fi

if [ -z "$PKG" ] && [ -n "$BASE_URL" ] && ! $FROM_SOURCE; then
	if [ "$WANT_VERSION" = "latest" ]; then
		if $DRY_RUN; then
			note "[dry-run] would resolve latest under $BASE_URL"
		elif try_fetch "$BASE_URL/latest.txt" "$TMP/latest.txt"; then
			WANT_VERSION=$(tr -d '[:space:]' <"$TMP/latest.txt")
		elif try_fetch "$BASE_URL/stable/latest.txt" "$TMP/latest.txt"; then
			WANT_VERSION=$(tr -d '[:space:]' <"$TMP/latest.txt")
		else
			die "cannot resolve latest version under $BASE_URL"
		fi
		[ -n "$WANT_VERSION" ] || die "empty latest.txt under $BASE_URL"
	fi
	PKG="$BASE_URL/saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz"
fi

if [ -n "$PKG" ]; then
	case "$PKG" in
	http://*|https://*)
		download_package "$PKG"
		;;
	*)
		prepare_local_package "$PKG"
		;;
	esac
elif $FROM_SOURCE || [ -z "$LOCAL_INSTALLER" ]; then
	FROM_SOURCE=true
	if [ -z "$SOURCE_URL" ]; then
		SOURCE_URL="https://github.com/Asunano/saopanel/archive/refs/heads/master.tar.gz"
	fi
	if $DRY_RUN; then
		note "[dry-run] no local checkout; would download $SOURCE_URL, build, and install"
		note "[dry-run] command: ALLOW_UNSIGNED=1 make release VERSION=$WANT_VERSION (unsigned local build)"
		note "[dry-run] then: bash deploy/install.sh --offline dist/saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz ${PASS[*]}"
		exit 0
	fi
	command -v curl >/dev/null 2>&1 || die "curl is required for --from-source"
	command -v tar >/dev/null 2>&1 || die "tar is required for --from-source"
	command -v make >/dev/null 2>&1 || die "make is required for --from-source"
	command -v go >/dev/null 2>&1 || die "Go 1.23+ is required for --from-source"
	fetch_source "$SOURCE_URL"
	LOCAL_INSTALLER="$TMP/src/deploy/install.sh"
	[ -f "$LOCAL_INSTALLER" ] || die "source archive has no deploy/install.sh"
	build_local "$TMP/src"
else
	build_local "$ROOT"
fi

if [ -z "$PKG" ] && $DRY_RUN; then
	exit 0
fi
[ -n "$PKG" ] || die "no package selected"

INSTALLER="$LOCAL_INSTALLER"
if [ -z "$INSTALLER" ]; then
	INSTALLER=$(installer_for_package "$PKG")
fi

note "installer: $INSTALLER"
run_installer "$INSTALLER" "$PKG"
