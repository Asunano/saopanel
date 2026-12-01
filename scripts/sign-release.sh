#!/usr/bin/env bash
#
# sign-release.sh — detached Ed25519 signatures for release metadata.
#
# The signing key is unencrypted PKCS#8 (PEM or DER) and must be supplied by
# path (SAOPANEL_RELEASE_SIGNING_KEY / --key) or base64 (the *_B64 form).
# Signatures are one-line base64 of the raw 64-byte Ed25519 signature.
#
# This helper deliberately asks for OpenSSL rather than shelling out to a
# bespoke signer: the same primitive is used by the installer and the verifier.
# OpenSSL 3.x is the supported release tool.
#
set -euo pipefail
umask 077

die() { printf 'sign-release: %s\n' "$*" >&2; exit 1; }

usage() {
	cat <<'EOF'
usage: sign-release.sh [--key FILE | --key-b64 B64] [--public-key-out FILE] FILE...

Environment (used when the matching option is absent):
  SAOPANEL_RELEASE_SIGNING_KEY       unencrypted Ed25519 PKCS#8 key file (PEM/DER)
  SAOPANEL_RELEASE_SIGNING_KEY_B64   base64 of that PEM or DER key

For each FILE, writes FILE.sig (base64 of the raw Ed25519 signature).
--public-key-out writes the raw 32-byte Ed25519 public key, base64 encoded.
It may be used without FILE arguments to derive the key for an installer pin.
EOF
}

need_value() { [ $# -ge 2 ] || die "$1 needs a value (see --help)"; }

key_file=${SAOPANEL_RELEASE_SIGNING_KEY:-}
key_b64=${SAOPANEL_RELEASE_SIGNING_KEY_B64:-}
key_file_opt=""
key_b64_opt=""
pub_out=""
files=()

while [ $# -gt 0 ]; do
	case "$1" in
	--key) need_value "$@"; key_file_opt=$2; shift ;;
	--key=*) key_file_opt=${1#*=} ;;
	--key-b64) need_value "$@"; key_b64_opt=$2; shift ;;
	--key-b64=*) key_b64_opt=${1#*=} ;;
	--public-key-out) need_value "$@"; pub_out=$2; shift ;;
	--public-key-out=*) pub_out=${1#*=} ;;
	-h | --help) usage; exit 0 ;;
	--) shift; files+=("$@"); break ;;
	-*) die "unknown argument: $1" ;;
	*) files+=("$1") ;;
	esac
	shift
done

[ ${#files[@]} -gt 0 ] || [ -n "$pub_out" ] ||
	{ usage >&2; die "no files to sign (or pass --public-key-out to derive the key only)"; }
command -v openssl >/dev/null 2>&1 || die "openssl is required to sign"

# Reject ambiguous key sources instead of silently preferring one. A release
# must have exactly one answer to "which key signed this?".
key_sources=0
[ -n "$key_file" ] && key_sources=$((key_sources + 1))
[ -n "$key_b64" ] && key_sources=$((key_sources + 1))
[ -n "$key_file_opt" ] && key_sources=$((key_sources + 1))
[ -n "$key_b64_opt" ] && key_sources=$((key_sources + 1))
[ "$key_sources" -eq 1 ] ||
	die "supply exactly one signing key via --key, --key-b64, SAOPANEL_RELEASE_SIGNING_KEY or SAOPANEL_RELEASE_SIGNING_KEY_B64"

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

raw_key="$WORK/private.key"
if [ -n "$key_file_opt" ]; then
	key_file=$key_file_opt
	key_b64=""
elif [ -n "$key_b64_opt" ]; then
	key_b64=$key_b64_opt
	key_file=""
fi

if [ -n "$key_file" ]; then
	[ -f "$key_file" ] || die "signing key file not found"
	raw_key=$key_file
else
	printf '%s' "$key_b64" | tr -d '[:space:]' >"$WORK/private.b64"
	openssl base64 -d -A -in "$WORK/private.b64" -out "$raw_key" 2>/dev/null ||
		die "SAOPANEL_RELEASE_SIGNING_KEY_B64 is not valid base64"
fi

# Normalise PEM/DER to an unencrypted PEM key. Encrypted keys are rejected
# rather than prompting: an unattended release must never wait on a tty.
key_pem="$WORK/private.pem"
if grep -aq '^-----BEGIN ' "$raw_key"; then
	openssl pkey -in "$raw_key" -passin pass: -out "$key_pem" 2>/dev/null </dev/null ||
		die "cannot read the signing key (need unencrypted Ed25519 PKCS#8)"
else
	openssl pkey -inform DER -in "$raw_key" -passin pass: -out "$key_pem" 2>/dev/null </dev/null ||
		die "cannot read the signing key (need unencrypted Ed25519 PKCS#8)"
fi
openssl pkey -in "$key_pem" -text -noout >"$WORK/key.info" 2>/dev/null ||
	die "cannot inspect the signing key"
grep -q '^ED25519 ' "$WORK/key.info" ||
	die "signing key is not Ed25519 (PKCS#8 Ed25519 required)"

pub_pem="$WORK/public.pem"
pub_der="$WORK/public.der"
openssl pkey -in "$key_pem" -pubout -out "$pub_pem" 2>/dev/null ||
	die "cannot derive the Ed25519 public key"
openssl pkey -pubin -in "$pub_pem" -outform DER -out "$pub_der" 2>/dev/null ||
	die "cannot encode the Ed25519 public key"
[ "$(wc -c <"$pub_der")" -eq 44 ] || die "unexpected Ed25519 public key encoding"
tail -c 32 "$pub_der" | openssl base64 -A >"$WORK/public.b64"

for file in "${files[@]}"; do
	[ -f "$file" ] || die "not a regular file: $file"
	sig_bin="$WORK/signature.bin"
	sig_tmp="$WORK/signature.b64"
	openssl pkeyutl -sign -rawin -inkey "$key_pem" -in "$file" -out "$sig_bin" 2>/dev/null ||
		die "Ed25519 signing failed for $file"
	[ "$(wc -c <"$sig_bin")" -eq 64 ] || die "unexpected Ed25519 signature size for $file"
	openssl pkeyutl -verify -pubin -inkey "$pub_pem" -rawin -in "$file" \
		-sigfile "$sig_bin" >/dev/null 2>&1 ||
		die "self-verification failed for $file"
	openssl base64 -A -in "$sig_bin" >"$sig_tmp"
	mv -f "$sig_tmp" "${file}.sig"
	chmod 0644 "${file}.sig"
	printf 'signed: %s\n' "$file"
done

if [ -n "$pub_out" ]; then
	{ cat "$WORK/public.b64"; printf '\n'; } >"$pub_out"
	chmod 0644 "$pub_out"
	printf 'public key: %s\n' "$pub_out"
fi
