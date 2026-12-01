#!/usr/bin/env bash
#
# verify-release.sh — verify detached Ed25519 signatures produced by
# sign-release.sh. FILE.sig is expected beside each FILE.
#
# The public key may be raw 32-byte Ed25519, SubjectPublicKeyInfo DER, or PEM,
# supplied directly or as base64. It is never printed.
#
set -euo pipefail
umask 077

die() { printf 'verify-release: %s\n' "$*" >&2; exit 1; }

usage() {
	cat <<'EOF'
usage: verify-release.sh (--pubkey B64 | --pubkey-file FILE) FILE...

Verifies FILE.sig beside each FILE. Accepted public-key encodings:
  * base64 of the raw 32-byte Ed25519 public key
  * base64 of SubjectPublicKeyInfo DER
  * base64 of a PEM public key
  * a FILE containing any of raw/DER/PEM (with --pubkey-file)

SAOPANEL_RELEASE_PUBKEY is used when --pubkey is omitted.
EOF
}

need_value() { [ $# -ge 2 ] || die "$1 needs a value (see --help)"; }

pub_b64=${SAOPANEL_RELEASE_PUBKEY:-}
pub_file=""
files=()
while [ $# -gt 0 ]; do
	case "$1" in
	--pubkey) need_value "$@"; pub_b64=$2; pub_file=""; shift ;;
	--pubkey=*) pub_b64=${1#*=}; pub_file="" ;;
	--pubkey-file) need_value "$@"; pub_file=$2; pub_b64=""; shift ;;
	--pubkey-file=*) pub_file=${1#*=}; pub_b64="" ;;
	-h | --help) usage; exit 0 ;;
	--) shift; files+=("$@"); break ;;
	-*) die "unknown argument: $1" ;;
	*) files+=("$1") ;;
	esac
	shift
done

[ ${#files[@]} -gt 0 ] || { usage >&2; die "no files to verify"; }
[ -n "$pub_b64" ] || [ -n "$pub_file" ] ||
	die "no public key (set SAOPANEL_RELEASE_PUBKEY or pass --pubkey/--pubkey-file)"
command -v openssl >/dev/null 2>&1 || die "openssl is required to verify signatures"

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

key_raw="$WORK/public.raw"
if [ -n "$pub_file" ]; then
	[ -f "$pub_file" ] || die "public key file not found"
	cp "$pub_file" "$key_raw"
else
	printf '%s' "$pub_b64" | tr -d '[:space:]' >"$WORK/public.b64"
	openssl base64 -d -A -in "$WORK/public.b64" -out "$key_raw" 2>/dev/null ||
		die "public key is not valid base64"
fi

key_pem="$WORK/public.pem"
if [ "$(wc -c <"$key_raw")" -eq 32 ]; then
	# Ed25519 SubjectPublicKeyInfo prefix:
	# 30 2a 30 05 06 03 2b 65 70 03 21 00 || 32-byte public key
	spki="$WORK/public.der"
	{
		printf '\060\052\060\005\006\003\053\145\160\003\041\000'
		cat "$key_raw"
	} >"$spki"
	openssl pkey -pubin -inform DER -in "$spki" -out "$key_pem" 2>/dev/null ||
		die "invalid raw Ed25519 public key"
elif grep -aq '^-----BEGIN ' "$key_raw"; then
	openssl pkey -pubin -in "$key_raw" -out "$key_pem" 2>/dev/null ||
		die "invalid PEM public key"
else
	openssl pkey -pubin -inform DER -in "$key_raw" -out "$key_pem" 2>/dev/null ||
		die "invalid DER public key (expected SubjectPublicKeyInfo)"
fi

openssl pkey -pubin -in "$key_pem" -text -noout >"$WORK/key.info" 2>/dev/null ||
	die "cannot inspect the public key"
grep -q '^ED25519 ' "$WORK/key.info" || die "public key is not Ed25519"

for file in "${files[@]}"; do
	[ -f "$file" ] || die "not a regular file: $file"
	sig="${file}.sig"
	[ -f "$sig" ] || die "signature missing: $sig"
	tr -d '\r\n' <"$sig" >"$WORK/signature.b64"
	[ "$(wc -c <"$WORK/signature.b64")" -eq 88 ] ||
		die "signature is not one-line base64 of 64 bytes: $sig"
	grep -Eq '^[A-Za-z0-9+/]{86}==$' "$WORK/signature.b64" ||
		die "signature is not valid Ed25519 base64: $sig"
	openssl base64 -d -A -in "$WORK/signature.b64" -out "$WORK/signature.bin" 2>/dev/null ||
		die "signature is not valid base64: $sig"
	[ "$(wc -c <"$WORK/signature.bin")" -eq 64 ] ||
		die "signature is not 64 bytes: $sig"
	openssl pkeyutl -verify -pubin -inkey "$key_pem" -rawin -in "$file" \
		-sigfile "$WORK/signature.bin" >/dev/null 2>&1 ||
		die "bad Ed25519 signature: $sig"
	if [ "$(basename "$file")" = versions.json ]; then
		grep -Eq '"version"[[:space:]]*:[[:space:]]*1([^0-9]|$)' "$file" ||
			die "versions.json: unsupported format"
		grep -Eq '"channel"[[:space:]]*:[[:space:]]*"(stable|beta)"' "$file" ||
			die "versions.json: channel must be stable or beta"
		grep -Eq '"versions"[[:space:]]*:[[:space:]]*\[' "$file" ||
			die "versions.json: versions array is missing"
	fi
	printf 'verified: %s\n' "$file"
done
