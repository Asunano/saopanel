#!/usr/bin/env bash
#
# Repeatable local test for the M7 installer downgrade gate and offline
# signature policy. Nothing here installs a panel, starts systemd, or touches
# the network: deploy/install.sh is sourced with its test seam
# (SAOPANEL_INSTALL_LIB_ONLY=1) and the real functions are exercised against
# temporary roots and stub packages.
#
# Run: bash tests/installer-downgrade-test.sh
#
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
INSTALLER="$ROOT/deploy/install.sh"
cd "$ROOT"

command -v openssl >/dev/null 2>&1 || {
	echo "installer-downgrade-test: openssl is required" >&2
	exit 1
}

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

pass() { printf 'PASS: %s\n' "$*"; }
fail() {
	printf 'FAIL: %s\n' "$*" >&2
	exit 1
}

# in_installer sources the real installer and evaluates a snippet. The snippet
# sees CASE_* environment variables from the caller.
in_installer() {
	local script=$1
	bash -c '
		set -euo pipefail
		export SAOPANEL_INSTALL_LIB_ONLY=1
		installer=$1
		script=$2
		set --
		. "$installer"
		eval "$script"
	' _ "$INSTALLER" "$script"
}

run_case() {
	local name=$1 want_rc=$2 script=$3 out rc
	if out=$(in_installer "$script" 2>&1); then
		rc=0
	else
		rc=$?
	fi
	if [ "$rc" -ne "$want_rc" ]; then
		printf '%s\n' "$out" >&2
		fail "$name: rc=$rc, want $want_rc"
	fi
	CASE_OUT=$out
	pass "$name"
}

check_out() {
	local name=$1 needle=$2
	case "$CASE_OUT" in
	*"$needle"*) ;;
	*)
		printf '%s\n' "$CASE_OUT" >&2
		fail "$name: output does not contain: $needle"
		;;
	esac
}

check_cmp() {
	local a=$1 b=$2 want=$3 got
	got=$(in_installer "version_compare '$a' '$b'")
	[ "$got" = "$want" ] || fail "version_compare $a $b = $got, want $want"
	pass "version_compare $a $b = $want"
}

# ---- version ordering -----------------------------------------------------
check_cmp 1.0.0 0.9.9 1
check_cmp 0.1.0 0.1.0 0
check_cmp v0.1.0 0.1.0 0
check_cmp 0.1.0-dev 0.1.0 -1
check_cmp 0.1.10 0.1.9 1
check_cmp 1.0.0-rc.2 1.0.0-rc.10 -1
check_cmp 1.0.0+build 1.0.0 0

# ---- CLI wiring -----------------------------------------------------------
flags=$(bash -c '
	set -euo pipefail
	export SAOPANEL_INSTALL_LIB_ONLY=1
	. "$1" --allow-downgrade
	printf "%s/%s" "$ALLOW_DOWNGRADE" "$FORCE_DOWNGRADE"
' _ "$INSTALLER")
[ "$flags" = "true/false" ] || fail "--allow-downgrade parsed as $flags"
pass "--allow-downgrade is wired to the same-major gate"

flags=$(bash -c '
	set -euo pipefail
	export SAOPANEL_INSTALL_LIB_ONLY=1
	. "$1" --force-downgrade
	printf "%s/%s" "$ALLOW_DOWNGRADE" "$FORCE_DOWNGRADE"
' _ "$INSTALLER")
[ "$flags" = "true/true" ] || fail "--force-downgrade parsed as $flags"
pass "--force-downgrade implies --allow-downgrade"

# ---- downgrade policy -----------------------------------------------------
policy='ROOT=$CASE_ROOT; BIN_DIR=$ROOT/bin; STATE_DIR=$ROOT/state; TARGET_VERSION=$CASE_TARGET; ALLOW_DOWNGRADE=$CASE_ALLOW; FORCE_DOWNGRADE=$CASE_FORCE; DRY_RUN=false; enforce_downgrade_policy'

new_root() {
	local name=$1 version=$2 dir
	dir="$TMP/$name"
	mkdir -p "$dir/bin" "$dir/state"
	printf '%s\n' "$version" >"$dir/VERSION"
	printf '%s' "$dir"
}

root=$(new_root same-major 1.2.0)
CASE_ROOT=$root CASE_TARGET=1.1.0 CASE_ALLOW=false CASE_FORCE=false \
	run_case "same-major downgrade is refused by default" 1 "$policy"
check_out "same-major refusal" "downgrade_blocked"
check_out "same-major refusal mentions --allow-downgrade" "--allow-downgrade"

CASE_ROOT=$root CASE_TARGET=1.1.0 CASE_ALLOW=true CASE_FORCE=false \
	run_case "same-major downgrade is allowed with --allow-downgrade" 0 "$policy"
check_out "same-major allowance" "downgrade allowed"

root=$(new_root cross-major 2.0.0)
CASE_ROOT=$root CASE_TARGET=1.9.0 CASE_ALLOW=true CASE_FORCE=false \
	run_case "cross-major downgrade ignores --allow-downgrade" 1 "$policy"
check_out "cross-major refusal" "cross-major"
check_out "cross-major refusal mentions --force-downgrade" "--force-downgrade"

CASE_ROOT=$root CASE_TARGET=1.9.0 CASE_ALLOW=true CASE_FORCE=true \
	run_case "cross-major downgrade needs --force-downgrade" 0 "$policy"
check_out "force warning" "不可逆"

root=$(new_root same-version 1.0.0)
CASE_ROOT=$root CASE_TARGET=1.0.0 CASE_ALLOW=false CASE_FORCE=false \
	run_case "same version is idempotent" 0 "$policy"
check_out "idempotent message" "idempotent"

root=$(new_root upgrade 0.9.0)
CASE_ROOT=$root CASE_TARGET=1.0.0 CASE_ALLOW=false CASE_FORCE=false \
	run_case "newer target is a normal upgrade" 0 "$policy"

root=$(new_root v-prefix v1.2.0)
CASE_ROOT=$root CASE_TARGET=1.1.0 CASE_ALLOW=true CASE_FORCE=false \
	run_case "v-prefixed installed version is parsed" 0 "$policy"
check_out "v-prefix allowance" "downgrade allowed"

# A binary version is authoritative when VERSION is absent.
root="$TMP/binary-version"
mkdir -p "$root/bin" "$root/state"
cat >"$root/bin/saopanel" <<'EOF'
#!/bin/sh
echo "saopanel 1.5.0 (commit test, built now, linux/amd64)"
EOF
chmod 0755 "$root/bin/saopanel"
CASE_ROOT=$root CASE_TARGET=1.4.0 CASE_ALLOW=true CASE_FORCE=false \
	run_case "installed version is read from the binary" 0 "$policy"
check_out "binary version detected" "installed 1.5.0"

root="$TMP/fresh"
mkdir -p "$root/bin" "$root/state"
CASE_ROOT=$root CASE_TARGET=1.0.0 CASE_ALLOW=false CASE_FORCE=false \
	run_case "fresh install skips the downgrade check" 0 "$policy"
check_out "fresh install message" "no installed version"

root=$(new_root unknown-target 1.0.0)
CASE_ROOT=$root CASE_TARGET="" CASE_ALLOW=false CASE_FORCE=false \
	run_case "unknown target version warns and continues" 0 "$policy"
check_out "unknown target warning" "target version unknown"

# ---- database backup retention -------------------------------------------
db_root="$TMP/db-retention"
mkdir -p "$db_root/state"
if command -v sqlite3 >/dev/null 2>&1; then
	sqlite3 "$db_root/state/saopanel.db" 'CREATE TABLE t (x INTEGER);'
else
	printf 'fake sqlite database\n' >"$db_root/state/saopanel.db"
fi
CASE_ROOT=$db_root run_case "database backup runs six times" 0 '
	ROOT=$CASE_ROOT
	BIN_DIR=$ROOT/bin
	STATE_DIR=$ROOT/state
	PANEL_SVC=saopanel-test-nonexistent
	SVC_USER=root
	DRY_RUN=false
	i=0
	while [ "$i" -lt 6 ]; do
		backup_panel_db >/dev/null
		i=$((i + 1))
	done
'
count=$(find "$db_root/state/backups" -name 'saopanel-*.db' -type f | wc -l | tr -d ' ')
[ "$count" -eq 5 ] || fail "database backup retention kept $count files, want 5"
pass "database backup keeps the newest 5 copies"

skip_root="$TMP/db-same-version"
mkdir -p "$skip_root/state"
printf 'db\n' >"$skip_root/state/saopanel.db"
CASE_ROOT=$skip_root run_case "same-version install skips the database backup" 0 '
	ROOT=$CASE_ROOT
	BIN_DIR=$ROOT/bin
	STATE_DIR=$ROOT/state
	VERSION_RELATION=same
	DRY_RUN=false
	backup_panel_db
'
check_out "same-version backup skip" "no migration, skipping backup"
[ ! -e "$skip_root/state/backups" ] ||
	fail "same-version install created a database backup"

mkdir -p "$TMP/db-fail/state"
printf 'db\n' >"$TMP/db-fail/state/saopanel.db"
printf 'not a directory\n' >"$TMP/db-fail/state/backups"
CASE_ROOT="$TMP/db-fail" run_case "database backup failure aborts the install" 1 '
	ROOT=$CASE_ROOT
	BIN_DIR=$ROOT/bin
	STATE_DIR=$ROOT/state
	PANEL_SVC=saopanel-test-nonexistent
	SVC_USER=root
	DRY_RUN=false
	backup_panel_db
'
check_out "database backup failure message" "cannot create database backup directory"

# ---- offline signature policy --------------------------------------------
openssl genpkey -algorithm ED25519 -out "$TMP/key1.pem" 2>/dev/null
openssl genpkey -algorithm ED25519 -out "$TMP/key2.pem" 2>/dev/null
pub1=$(openssl pkey -in "$TMP/key1.pem" -pubout -outform DER 2>/dev/null |
	tail -c 32 | openssl base64 -A)

make_pkg() {
	local dir=$1 version=$2 archive
	mkdir -p "$dir/stage"
	printf '#!/bin/sh\nexit 0\n' >"$dir/stage/saopanel"
	printf '#!/bin/sh\nexit 0\n' >"$dir/stage/saopanel-agent"
	printf '%s\n' "$version" >"$dir/stage/VERSION"
	archive="saopanel_${version}_linux_amd64.tar.gz"
	tar -C "$dir/stage" -czf "$dir/$archive" saopanel saopanel-agent VERSION
	rm -rf "$dir/stage"
	(cd "$dir" && sha256sum "$archive" >SHA256SUMS)
}

offline='ROOT=$CASE_ROOT; BIN_DIR=$ROOT/bin; STATE_DIR=$ROOT/state; ARCH=amd64; NO_AGENT=true; AGENT_ONLY=false; DRY_RUN=false; OFFLINE_PKG=$CASE_PKG; WANT_VERSION=${CASE_WANT:-latest}; RELEASE_PUBKEY=${CASE_PUB:-}; ALLOW_DOWNGRADE=false; FORCE_DOWNGRADE=false; fetch_package'

mk_empty_root() {
	local dir="$TMP/$1"
	mkdir -p "$dir/bin" "$dir/state"
	printf '%s' "$dir"
}

pkg="$TMP/offline-ok"
make_pkg "$pkg" 1.0.0
bash scripts/sign-release.sh --key "$TMP/key1.pem" "$pkg/SHA256SUMS" >/dev/null
root=$(mk_empty_root offline-ok-root)
CASE_ROOT=$root CASE_PKG=$pkg CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline signed directory is accepted" 0 "$offline"
check_out "offline signature" "signature: SHA256SUMS ok"
check_out "offline package version" "package 1.0.0"

# A legacy package without VERSION can still get downgrade protection from the
# documented release file name.
pkg_legacy="$TMP/offline-legacy"
mkdir -p "$pkg_legacy/stage"
printf '#!/bin/sh\nexit 0\n' >"$pkg_legacy/stage/saopanel"
tar -C "$pkg_legacy/stage" -czf "$pkg_legacy/saopanel_3.0.0_linux_amd64.tar.gz" saopanel
rm -rf "$pkg_legacy/stage"
(cd "$pkg_legacy" && sha256sum saopanel_3.0.0_linux_amd64.tar.gz >SHA256SUMS)
bash scripts/sign-release.sh --key "$TMP/key1.pem" "$pkg_legacy/SHA256SUMS" >/dev/null
root=$(mk_empty_root offline-legacy-root)
CASE_ROOT=$root CASE_PKG=$pkg_legacy CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline legacy package derives its version from the file name" 0 "$offline"
check_out "offline legacy version" "package 3.0.0"

pkg_v="$TMP/offline-v"
make_pkg "$pkg_v" v1.0.0
bash scripts/sign-release.sh --key "$TMP/key1.pem" "$pkg_v/SHA256SUMS" >/dev/null
root=$(mk_empty_root offline-v-root)
CASE_ROOT=$root CASE_PKG=$pkg_v CASE_PUB=$pub1 CASE_WANT=1.0.0 \
	run_case "offline version lookup accepts an optional v prefix" 0 "$offline"
check_out "offline v-prefix version" "package 1.0.0"

pkg_tamper="$TMP/offline-tamper"
cp -a "$pkg" "$pkg_tamper"
printf 'tampered\n' >>"$pkg_tamper/saopanel_1.0.0_linux_amd64.tar.gz"
root=$(mk_empty_root offline-tamper-root)
CASE_ROOT=$root CASE_PKG=$pkg_tamper CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline valid signature does not hide a tampered package" 1 "$offline"
check_out "offline tampered package" "checksum mismatch"

root=$(mk_empty_root offline-version-mismatch-root)
CASE_ROOT=$root CASE_PKG="$pkg/saopanel_1.0.0_linux_amd64.tar.gz" \
	CASE_PUB=$pub1 CASE_WANT=2.0.0 \
	run_case "offline package VERSION must match --version" 1 "$offline"
check_out "offline package version mismatch" "does not match requested version"

pkg_nosig="$TMP/offline-nosig"
cp -a "$pkg" "$pkg_nosig"
rm -f "$pkg_nosig/SHA256SUMS.sig"
root=$(mk_empty_root offline-nosig-root)
CASE_ROOT=$root CASE_PKG=$pkg_nosig CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline pinned key rejects a missing SHA256SUMS.sig" 1 "$offline"
check_out "missing offline signature" "SHA256SUMS.sig"

pkg_badsig="$TMP/offline-badsig"
cp -a "$pkg" "$pkg_badsig"
head -c 64 /dev/zero | openssl base64 -A >"$pkg_badsig/SHA256SUMS.sig"
root=$(mk_empty_root offline-badsig-root)
CASE_ROOT=$root CASE_PKG=$pkg_badsig CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline pinned key rejects a bad signature" 1 "$offline"
check_out "bad offline signature" "signature verification FAILED"

pkg_wrongkey="$TMP/offline-wrongkey"
cp -a "$pkg" "$pkg_wrongkey"
bash scripts/sign-release.sh --key "$TMP/key2.pem" "$pkg_wrongkey/SHA256SUMS" >/dev/null
root=$(mk_empty_root offline-wrongkey-root)
CASE_ROOT=$root CASE_PKG=$pkg_wrongkey CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline pinned key rejects the wrong key" 1 "$offline"
check_out "wrong offline key" "signature verification FAILED"

# A single package with only a .sha256 sidecar stays usable without a key,
# but a pinned key refuses it because there is no SHA256SUMS signature.
pkg_sha="$TMP/offline-sha"
mkdir -p "$pkg_sha/stage" "$pkg_sha/root/bin" "$pkg_sha/root/state"
printf '#!/bin/sh\nexit 0\n' >"$pkg_sha/stage/saopanel"
printf '1.0.0\n' >"$pkg_sha/stage/VERSION"
tar -C "$pkg_sha/stage" -czf "$pkg_sha/custom.tar.gz" saopanel VERSION
rm -rf "$pkg_sha/stage"
(cd "$pkg_sha" && sha256sum custom.tar.gz >custom.tar.gz.sha256)
root=$(mk_empty_root offline-sha-root)
CASE_ROOT=$root CASE_PKG="$pkg_sha/custom.tar.gz" CASE_PUB= CASE_WANT=latest \
	run_case "offline without a key allows a .sha256 sidecar" 0 "$offline"
check_out "offline unsigned warning" "未验签（UNSIGNED）"

CASE_ROOT=$root CASE_PKG="$pkg_sha/custom.tar.gz" CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline pinned key refuses a .sha256-only package" 1 "$offline"
check_out "offline sha-only refusal" "requires"
check_out "offline sha-only refusal names SHA256SUMS" "SHA256SUMS"

# A directory with latest.txt is resolved like a channel; with a pinned key the
# pointer signature is mandatory before the version is parsed.
pkg_latest="$TMP/offline-latest"
make_pkg "$pkg_latest" 1.0.0
printf '1.0.0\n' >"$pkg_latest/latest.txt"
bash scripts/sign-release.sh --key "$TMP/key1.pem" \
	"$pkg_latest/SHA256SUMS" "$pkg_latest/latest.txt" >/dev/null
root=$(mk_empty_root offline-latest-root)
CASE_ROOT=$root CASE_PKG=$pkg_latest CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline latest.txt is verified before it is used" 0 "$offline"
check_out "offline latest version" "latest = 1.0.0"

# Ambiguous directories are refused instead of guessing an architecture or a
# version.
pkg_amb="$TMP/offline-ambiguous"
make_pkg "$pkg_amb" 1.0.0
make_pkg_other="$TMP/offline-ambiguous-other"
make_pkg "$make_pkg_other" 1.1.0
cp "$make_pkg_other/saopanel_1.1.0_linux_amd64.tar.gz" "$pkg_amb/"
cat "$make_pkg_other/SHA256SUMS" >>"$pkg_amb/SHA256SUMS"
bash scripts/sign-release.sh --key "$TMP/key1.pem" "$pkg_amb/SHA256SUMS" >/dev/null
root=$(mk_empty_root offline-ambiguous-root)
CASE_ROOT=$root CASE_PKG=$pkg_amb CASE_PUB=$pub1 CASE_WANT=latest \
	run_case "offline directory with two versions is ambiguous" 1 "$offline"
check_out "offline ambiguity" "packages and no latest.txt"

echo "installer-downgrade-test: all checks passed"
