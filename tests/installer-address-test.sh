#!/usr/bin/env bash
#
# Address detection for the installer summary: public IPv4 first, explicit
# --public-ip/SAOPANEL_PUBLIC_IP override, and IPv6 URL bracketing.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
INSTALLER="$ROOT/deploy/install.sh"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

pass() { printf 'PASS: %s\n' "$*"; }
fail() {
	printf 'FAIL: %s\n' "$*" >&2
	exit 1
}

in_installer() {
	local script=$1
	bash -c '
		set -euo pipefail
		script=$1
		installer=$2
		export SAOPANEL_INSTALL_LIB_ONLY=1
		set --
		. "$installer"
		eval "$script"
	' _ "$script" "$INSTALLER"
}

[ "$(in_installer 'PUBLIC_IP=203.0.113.7; detect_server_ip')" = "203.0.113.7" ] ||
	fail "explicit PUBLIC_IP override not used"
pass "explicit PUBLIC_IP override wins"

if in_installer 'is_public_ipv4 10.0.0.1' 2>/dev/null; then
	fail "private IPv4 accepted"
fi
in_installer 'is_public_ipv4 8.8.8.8' || fail "public IPv4 rejected"
pass "public/private IPv4 classification"

[ "$(in_installer 'url_host "2001:db8::1"')" = "[2001:db8::1]" ] ||
	fail "IPv6 URL host not bracketed"
pass "IPv6 URL bracketing"

mkdir -p "$TMP/bin"
printf '#!/bin/sh\nprintf "8.8.8.8\\n"\n' >"$TMP/bin/curl"
chmod +x "$TMP/bin/curl"
got=$(PATH="$TMP/bin:$PATH" in_installer 'PUBLIC_IP=""; detect_server_ip')
[ "$got" = "8.8.8.8" ] || fail "probe did not pick public IPv4: $got"
pass "public IPv4 probe result is used"

# print_next writes the public address into the summary and url.txt.
mkdir -p "$TMP/root/etc"
printf '0.7.4\n' >"$TMP/root/VERSION"
out=$(in_installer "
	ROOT='$TMP/root'; ETC_DIR='$TMP/root/etc'; PORT=21509; ENTRANCE_PATH=TestGate123
	NO_SECRET=false; NO_CLEAR=true; DRY_RUN=false; VERBOSE=false
	PUBLIC_IP=203.0.113.7; TARGET_VERSION=0.7.4; PANEL_SVC=saopanel
	AGENT_TOKEN=''; SVC_USER=saopanel
	print_next
")
case "$out" in
*"http://203.0.113.7:21509/TestGate123"*) ;;
*) fail "summary did not show public IP URL" ;;
esac
grep -q 'http://203.0.113.7:21509/TestGate123' "$TMP/root/etc/url.txt" ||
	fail "url.txt did not contain public IP URL"
case "$out" in
*"ws://203.0.113.7:21509/agent"*) ;;
*) fail "agent URL did not use public IP" ;;
esac
pass "summary and url.txt use the public IP"

echo "installer-address-test: all checks passed"
