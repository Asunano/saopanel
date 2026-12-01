#!/usr/bin/env bash
#
# Repeatable local test for the M7 release-signature path. It generates a
# throwaway key, signs latest.txt and SHA256SUMS, then exercises both the
# standalone verifier and the installer's real parser/verifier functions.
#
# Run: bash tests/release-signature-test.sh
#
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

command -v openssl >/dev/null 2>&1 || {
	echo "release-signature-test: openssl is required" >&2
	exit 1
}

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

pass() { printf 'PASS: %s\n' "$*"; }
fail() {
	printf 'FAIL: %s\n' "$*" >&2
	exit 1
}
expect_fail() {
	if "$@" >/dev/null 2>&1; then
		fail "expected command to fail: $*"
	fi
}

openssl genpkey -algorithm ED25519 -out "$TMP/key1.pem" 2>/dev/null
openssl pkey -in "$TMP/key1.pem" -pubout -out "$TMP/key1.pub.pem" 2>/dev/null
openssl pkey -in "$TMP/key1.pem" -outform DER -out "$TMP/key1.der" 2>/dev/null
openssl genpkey -algorithm ED25519 -out "$TMP/key2.pem" 2>/dev/null
openssl pkey -in "$TMP/key2.pem" -pubout -out "$TMP/key2.pub.pem" 2>/dev/null

pub1=$(openssl pkey -pubin -in "$TMP/key1.pub.pem" -outform DER 2>/dev/null |
	tail -c 32 | openssl base64 -A)
pub1_der=$(openssl pkey -pubin -in "$TMP/key1.pub.pem" -outform DER 2>/dev/null |
	openssl base64 -A)
pub2=$(openssl pkey -pubin -in "$TMP/key2.pub.pem" -outform DER 2>/dev/null |
	tail -c 32 | openssl base64 -A)

printf 'v0.1.0\n' >"$TMP/latest.txt"
printf '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  saopanel_v0.1.0_linux_amd64.tar.gz\n' \
	>"$TMP/SHA256SUMS"
cat >"$TMP/versions.json" <<'EOF'
{"version":1,"generated_at":"2026-12-01T00:00:00Z","channel":"stable","versions":[{"version":"0.1.0","released_at":"2026-12-01T00:00:00Z","notes":"","arch":{"amd64":{"sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","url":"https://get.saopanel.com/stable/saopanel_0.1.0_linux_amd64.tar.gz"}}}]}
EOF

bash scripts/sign-release.sh --key "$TMP/key1.pem" --public-key-out "$TMP/pub.b64" \
	"$TMP/latest.txt" "$TMP/SHA256SUMS" "$TMP/versions.json" >/dev/null
[ "$(cat "$TMP/pub.b64")" = "$pub1" ] || fail "public key output does not match key1"
[ "$(wc -c <"$TMP/latest.txt.sig")" -eq 88 ] || fail "latest signature is not one base64 line"
pass "sign-release wrote 64-byte Ed25519 signatures using a PKCS#8 PEM key"

bash scripts/sign-release.sh --key "$TMP/key1.pem" --public-key-out "$TMP/pub-only.b64" >/dev/null
[ "$(cat "$TMP/pub-only.b64")" = "$pub1" ] ||
	fail "sign-release --public-key-out without files did not derive the key"
pass "sign-release derives a public key without signing a file"

bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/latest.txt" "$TMP/SHA256SUMS" "$TMP/versions.json" >/dev/null
pass "verify-release accepted raw 32-byte base64 public key"

bash scripts/verify-release.sh --pubkey "$pub1_der" "$TMP/latest.txt" >/dev/null
pass "verify-release accepted SubjectPublicKeyInfo DER base64 public key"

openssl pkey -pubin -in "$TMP/key1.pub.pem" -outform DER 2>/dev/null |
	tail -c 32 >"$TMP/pub.raw"
bash scripts/verify-release.sh --pubkey-file "$TMP/pub.raw" "$TMP/latest.txt" >/dev/null
pass "verify-release accepted a raw public key file"

bash scripts/verify-release.sh --pubkey-file "$TMP/key1.pub.pem" "$TMP/latest.txt" >/dev/null
pass "verify-release accepted a PEM public key file"

key1_b64=$(openssl base64 -A -in "$TMP/key1.pem")
SAOPANEL_RELEASE_SIGNING_KEY_B64="$key1_b64" \
	bash scripts/sign-release.sh "$TMP/SHA256SUMS" >/dev/null
bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/SHA256SUMS" >/dev/null
pass "sign-release accepted SAOPANEL_RELEASE_SIGNING_KEY_B64"

SAOPANEL_RELEASE_SIGNING_KEY="$TMP/key1.der" \
	bash scripts/sign-release.sh "$TMP/latest.txt" >/dev/null
bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/latest.txt" >/dev/null
pass "sign-release accepted a PKCS#8 DER key path"

mkdir -p "$TMP/tampered"
cp "$TMP/latest.txt" "$TMP/tampered/latest.txt"
cp "$TMP/latest.txt.sig" "$TMP/tampered/latest.txt.sig"
printf 'v0.1.1\n' >>"$TMP/tampered/latest.txt"
expect_fail bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/tampered/latest.txt"
pass "tampered latest.txt was rejected"

mkdir -p "$TMP/badsig"
cp "$TMP/latest.txt" "$TMP/badsig/latest.txt"
head -c 64 /dev/zero | openssl base64 -A >"$TMP/badsig/latest.txt.sig"
expect_fail bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/badsig/latest.txt"
pass "well-formed but wrong signature was rejected"

mkdir -p "$TMP/missing"
cp "$TMP/latest.txt" "$TMP/missing/latest.txt"
expect_fail bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/missing/latest.txt"
pass "missing signature file was rejected"

expect_fail bash scripts/verify-release.sh --pubkey "$pub2" "$TMP/latest.txt"
pass "wrong public key was rejected"

# versions.json has its own contract: the same signature path plus a shape
# check so a well-signed but malformed feed cannot reach the panel.
mkdir -p "$TMP/versions-tampered"
cp "$TMP/versions.json" "$TMP/versions.json.sig" "$TMP/versions-tampered/"
sed -i 's/"0.1.0"/"0.1.1"/' "$TMP/versions-tampered/versions.json"
expect_fail bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/versions-tampered/versions.json"
pass "tampered versions.json was rejected"

mkdir -p "$TMP/versions-missing"
cp "$TMP/versions.json" "$TMP/versions-missing/versions.json"
expect_fail bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/versions-missing/versions.json"
pass "missing versions.json.sig was rejected"

expect_fail bash scripts/verify-release.sh --pubkey "$pub2" "$TMP/versions.json"
pass "versions.json with the wrong public key was rejected"

mkdir -p "$TMP/versions-bad"
printf '{"version":2,"channel":"stable","versions":[]}\n' >"$TMP/versions-bad/versions.json"
bash scripts/sign-release.sh --key "$TMP/key1.pem" "$TMP/versions-bad/versions.json" >/dev/null
expect_fail bash scripts/verify-release.sh --pubkey "$pub1" "$TMP/versions-bad/versions.json"
pass "structurally invalid versions.json was rejected"

# Exercise deploy/install.sh's actual public-key parser and verifier, not a
# copy. SAOPANEL_INSTALL_LIB_ONLY stops the installer before any system action.
installer_verify() {
	bash -c '
		set -euo pipefail
		installer=$1
		work=$2
		file=$3
		sums=$4
		export SAOPANEL_INSTALL_LIB_ONLY=1
		set --
		. "$installer"
		WORK=$work
		mkdir -p "$WORK"
		prepare_release_pubkey
		verify_release_signature "$file" "$file.sig" latest.txt
		verify_release_signature "$sums" "$sums.sig" SHA256SUMS
	' _ "$ROOT/deploy/install.sh" "$TMP/installer-work" "$TMP/latest.txt" "$TMP/SHA256SUMS"
}

SAOPANEL_RELEASE_PUBKEY=$pub1 installer_verify >/dev/null
pass "install.sh parsed the pinned key and verified latest.txt + SHA256SUMS"

SAOPANEL_RELEASE_PUBKEY=$pub1_der installer_verify >/dev/null
pass "install.sh accepted a SubjectPublicKeyInfo DER base64 key"

SAOPANEL_BUILTIN_RELEASE_PUBKEY=$pub1 installer_verify >/dev/null
pass "install.sh used the built-in public key when no explicit key was passed"

flag_value=$(bash -c '
	installer=$1
	shift
	export SAOPANEL_INSTALL_LIB_ONLY=1
	. "$installer"
	printf "%s" "$RELEASE_PUBKEY"
' _ "$ROOT/deploy/install.sh" --pubkey "$pub1")
[ "$flag_value" = "$pub1" ] || fail "install.sh did not parse --pubkey"
pass "install.sh parses --pubkey"

file_value=$(bash -c '
	installer=$1
	key_file=$2
	export SAOPANEL_INSTALL_LIB_ONLY=1
	shift 2
	set -- --pubkey-file "$key_file"
	. "$installer"
	printf "%s" "$RELEASE_PUBKEY"
' _ "$ROOT/deploy/install.sh" "$TMP/pub.b64")
[ "$file_value" = "$pub1" ] || fail "install.sh did not read --pubkey-file"
pass "install.sh parses --pubkey-file"

if SAOPANEL_RELEASE_PUBKEY=$pub2 installer_verify >/dev/null 2>&1; then
	fail "install.sh accepted signatures with the wrong public key"
fi
pass "install.sh rejected signatures with the wrong public key"

warning=$(bash -c '
	installer=$1
	export SAOPANEL_INSTALL_LIB_ONLY=1
	set --
	. "$installer"
	warn_unverified "fixture"
' _ "$ROOT/deploy/install.sh" 2>&1)
case "$warning" in
*"未验签（UNSIGNED）"*) ;;
*) fail "install.sh unsigned warning does not contain 未验签（UNSIGNED）" ;;
esac
pass "install.sh prints the explicit unsigned warning"

mkdir -p "$TMP/installer-bad"
cp "$TMP/latest.txt" "$TMP/SHA256SUMS" "$TMP/latest.txt.sig" "$TMP/SHA256SUMS.sig" \
	"$TMP/installer-bad/"
printf 'v9.9.9\n' >>"$TMP/installer-bad/latest.txt"
if (
	export SAOPANEL_INSTALL_LIB_ONLY=1
	set --
	. "$ROOT/deploy/install.sh"
	WORK="$TMP/installer-bad-work"
	mkdir -p "$WORK"
	RELEASE_PUBKEY=$pub1
	prepare_release_pubkey
	verify_release_signature "$TMP/installer-bad/latest.txt" \
		"$TMP/installer-bad/latest.txt.sig" latest.txt
) >/dev/null 2>&1; then
	fail "install.sh accepted a tampered latest.txt"
fi
pass "install.sh rejected a tampered latest.txt"

mkdir -p "$TMP/installer-missing"
cp "$TMP/latest.txt" "$TMP/SHA256SUMS" "$TMP/SHA256SUMS.sig" "$TMP/installer-missing/"
if (
	export SAOPANEL_INSTALL_LIB_ONLY=1
	set --
	. "$ROOT/deploy/install.sh"
	WORK="$TMP/installer-missing-work"
	mkdir -p "$WORK"
	RELEASE_PUBKEY=$pub1
	prepare_release_pubkey
	verify_release_signature "$TMP/installer-missing/latest.txt" \
		"$TMP/installer-missing/latest.txt.sig" latest.txt
) >/dev/null 2>&1; then
	fail "install.sh accepted a missing latest.txt.sig"
fi
pass "install.sh rejected a missing latest.txt.sig"

# A flat HTTPS base appends --proto/--proto-redir. They must come before -o:
# curl treats the argument after -o as the output filename, so an option there
# silently redirects the body to stdout and never creates latest.txt.sig.
mkdir -p "$TMP/bin"
cat >"$TMP/bin/curl" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$@" >>"$CURL_LOG"
exit 22
EOF
chmod +x "$TMP/bin/curl"
(
	export PATH="$TMP/bin:$PATH"
	export CURL_LOG="$TMP/curl.args"
	export TMPDIR="$TMP"
	export SAOPANEL_INSTALL_LIB_ONLY=1
	set --
	. "$ROOT/deploy/install.sh"
	BASE_URL="https://release.example/v0.1.0"
	CHANNEL="stable"
	WANT_VERSION="latest"
	RELEASE_PUBKEY=""
	PROXY=""
	ARCH="amd64"
	fetch_package
) >/dev/null 2>&1 || true
awk '/^-o$/{getline n; if (n !~ /^\//) exit 1}' "$TMP/curl.args" ||
	fail "install.sh put an option after curl -o"
pass "install.sh keeps curl -o next to its output file on HTTPS bases"

echo "release-signature-test: all checks passed"
