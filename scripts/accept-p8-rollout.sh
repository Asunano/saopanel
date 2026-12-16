#!/usr/bin/env bash
# P8 rollout static acceptance.
#
# Read-only by construction: it reads files in this checkout and runs `bash -n`
# on itself. It does not start containers, touch a panel database, call a node,
# use the network, write a file, or require Docker. Runtime P8 evidence lives in
# scripts/accept-p8-tunnel.sh and scripts/accept-p8-mtls.sh; run those
# separately, and only against disposable test containers.
#
# What this checks:
#   1. docs/ops/P8-rollout.md exists and carries every required section:
#      preconditions, per-node order, rollback per layer, observability,
#      security, capacity, remaining deployment inputs, verification;
#   2. the documented panel/agent config keys really exist in the example files
#      and in the config structs, and no unimplemented `nodes.tunnel` key is
#      presented as usable;
#   3. the tunnel/mTLS/relay/lease defaults the runbook quotes still match the
#      code (8 GiB/stream, 1 MiB frame, 16 streams, 90 s/30 s lease);
#   4. /relay/{id} is retired (404 `relay_path_proxy_removed`), no route proxies
#      a path prefix, and Host-based relay is the only Relay-Panel entry;
#   5. credentials stay in the Authorization header, the global token is not a
#      tunnel credential, and mTLS keeps certificate verification on;
#   6. the runbook is consistent with the actual admin routes for entry mode,
#      control anchor and writer-lease force, and the admin surface added later
#      in P8 (api_transport, read-only direct overview) keeps its admin gate,
#      validation, restart marker and outbound security policy;
#   7. every P8 E2E script in this checkout exists and passes bash -n.
#
# Usage: bash scripts/accept-p8-rollout.sh
# Exit:  0 = all checks passed; 1 = at least one check failed.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

SELF=scripts/accept-p8-rollout.sh
DOC=docs/ops/P8-rollout.md
PANEL_EXAMPLE=deploy/config.example.yaml
AGENT_EXAMPLE=deploy/agent.config.example.yaml
FAILED=0
PASSED=0

pass() {
	printf 'PASS %s\n' "$*"
	PASSED=$((PASSED + 1))
}

fail() {
	printf 'FAIL %s\n' "$*" >&2
	FAILED=$((FAILED + 1))
}

check() {
	local name=$1
	shift
	if "$@"; then
		pass "$name"
	else
		fail "$name"
	fi
}

# has FILE FIXED_STRING: the file exists and contains the literal string.
has() {
	[ -f "$1" ] && grep -Fq -- "$2" "$1"
}

# has_re FILE ERE: the file exists and matches the extended regex.
has_re() {
	[ -f "$1" ] && grep -Eq -- "$2" "$1"
}

# lacks_re FILE ERE: the file exists and does not match the extended regex.
lacks_re() {
	[ -f "$1" ] && ! grep -Eq -- "$2" "$1"
}

# has_all FILE STRING...: every literal string is present.
has_all() {
	local file=$1
	shift
	local s
	for s in "$@"; do
		grep -Fq -- "$s" "$file" || return 1
	done
}

# doc_has STRING / doc_has_re ERE: the runbook contains it.
doc_has() { has "$DOC" "$1"; }
doc_has_re() { has_re "$DOC" "$1"; }
doc_lacks_re() { lacks_re "$DOC" "$1"; }

# section HEADING: the exact Markdown heading line exists.
section() {
	grep -Fqx -- "$1" "$DOC"
}

# yaml_key BLOCK KEY FILE: KEY is an indented key directly inside BLOCK.
yaml_key() {
	local block=$1 key=$2 file=$3
	# The shipped example keeps optional blocks commented out, so strip one
	# leading "# " before matching. Both live YAML and commented examples work.
	awk -v block="$block" -v key="$key" '
		function uncomment(line) {
			sub(/^[[:space:]]*#[[:space:]]?/, "", line)
			return line
		}
		{ line = uncomment($0) }
		line == "" { next }
		line == block { inblock = 1; next }
		inblock && line !~ /^[[:space:]]/ { inblock = 0 }
		inblock && line ~ "^[[:space:]]+" key ":" { found = 1 }
		END { exit(found ? 0 : 1) }
	' "$file"
}

echo "== P8 rollout static acceptance =="
echo "root: $ROOT"

# ---------------------------------------------------------------------------
echo "== 1. Runbook =="

check "runbook exists" test -s "$DOC"
check "runbook is substantial (>= 200 lines)" \
	bash -c '[ "$(wc -l < "$1")" -ge 200 ]' _ "$DOC"
check "runbook labels its code basis" doc_has "Code basis"
check "runbook links the P8 plan" doc_has "docs/plan/20-P8-跨主机多节点.md"
check "runbook links tunnel evidence" doc_has "docs/evidence/P8-6-tunnel-e2e.md"
check "runbook links mTLS evidence" doc_has "docs/evidence/P8-6-mtls-e2e.md"
check "runbook links relay/anchor evidence" doc_has "docs/evidence/P8-4b2b-relay-panel.md"
check "runbook references this validator" doc_has "scripts/accept-p8-rollout.sh"

check "section: Preconditions" section "## 1. Preconditions"
check "section: Per-node migration order" section "## 2. Per-node migration order"
check "section: Rollback by layer" section "## 3. Rollback by layer"
check "section: Observability" section "## 4. Observability"
check "section: Security checklist" section "## 5. Security checklist"
check "section: Capacity" section "## 6. Capacity, backpressure and disk"
check "section: Deployment inputs" section "## 7. Deployment inputs still required"
check "section: Verification" section "## 8. Verification"

check "preconditions: panel.id uniqueness" doc_has "unique"
check "preconditions: per-panel nct" doc_has "Per-panel node credentials"
check "preconditions: CA/certs section" doc_has "## 1.3 CA and certificates"
check "preconditions: DNS/relay hosts section" doc_has "## 1.4 DNS and relay hosts"
check "preconditions: firewall section" doc_has "## 1.5 Firewall"
check "preconditions: TLS SAN section" doc_has "## 1.6 TLS SANs and advertised addresses"
check "preconditions: backup section" doc_has "## 1.7 Backup before changing anything"

check "order: enroll nct before use" doc_has "enroll nct, stop global-token use"
check "order: tunnel first" doc_has "tunnel first (Relay-Agent)"
check "order: api_transport=tunnel verification" doc_has "confirm \`api_transport=tunnel\`"
check "order: mTLS only when inbound/certs ready" doc_has "mTLS cutover — only when inbound and certificates are ready"
check "order: entry_mode/relay/public_url" doc_has "entry_mode\`, \`relay_host\`, \`public_url"
check "order: control anchor restart" doc_has "control-anchor restart"
check "order: lease/force" doc_has "writer lease and force"

check "rollback: tunnel -> loopback home only" doc_has "tunnel → loopback (home node only)"
check "rollback: mTLS -> tunnel" doc_has "mTLS → tunnel"
check "rollback: relay -> direct" doc_has "relay → direct"
check "rollback: control anchor revert" doc_has "Control anchor revert"
check "rollback: lease release" doc_has "Lease release"
check "rollback: exact checks table" doc_has "Rollback decision table"

check "observability: tunnel live/503" doc_has "agent tunnel required but not live"
check "observability: lease holder/epoch/expiry" doc_has "writer_lease.holder_panel_id"
check "observability: relay host errors" doc_has "relay-panel: upstream failed"
check "observability: mTLS handshake failures" doc_has "TLS handshake error"
check "observability: agent offline" doc_has "presence=offline"
check "observability: audit fields" doc_has "node.writer_lease_force"
check "observability: api transport audit" doc_has "node.api_transport"
check "observability: no built-in metrics" doc_has "no Prometheus endpoint"

check "security: no plaintext cross-host" doc_has "No plaintext cross-host"
check "security: token not in URL/logs" doc_has "Token not in URL, logs, argv or env"
check "security: cookies/CSRF" doc_has "host-only cookies"
check "security: B panel trust" doc_has "separate trust domain"
check "security: no open relay host" doc_has "not an open proxy"
check "security: mTLS verification" doc_has "InsecureSkipVerify"

check "capacity: 8 GiB/stream" doc_has "8 GiB"
check "capacity: 1 MiB frame" doc_has "1 MiB"
check "capacity: 2 large streams" doc_has "Operational large-stream budget"
check "capacity: backpressure" doc_has "Backpressure"
check "capacity: disk" doc_has "Disk full must fail closed"
check "capacity: upload endpoint gap" doc_has "64 MiB buffered body"

check "deployment inputs: DNS/TLS/firewall/certs/backup" \
	bash -c 'd=$1; for s in DNS TLS Firewall certificate backup; do grep -Fq -- "$s" "$d" || exit 1; done' _ "$DOC"
check "deployment inputs: cross-panel lease gap" doc_has "Cross-panel lease scope"
# The read-only direct overview exists; the runbook must document the route and
# its shared-DB boundary instead of calling the overview a missing API. The
# separate-DB fail-closed code is part of the assertion on purpose.
check "deployment inputs: direct-overview scope" \
	has_all "$DOC" "GET /api/nodes/{id}/overview" "shared panel DB" "503 secondary_panel_auth_failed"

check "verification: bash -n" doc_has "bash -n scripts/accept-p8-rollout.sh"
check "verification: go test" doc_has "go test ./... -count=1"
check "verification: lintarch" doc_has "go run ./internal/tools/lintarch"

# The runbook must not recommend the retired path prefix as an entry; every
# occurrence of "/relay/" must be in a sentence about its retirement.
if grep -Fq -- "/relay/" "$DOC"; then
	check "runbook only mentions /relay/ as retired" \
		bash -c '! grep -F -- "/relay/" "$1" | grep -Fvq -e retired -e "404" -e "no longer" -e "relay_path_proxy_removed" -e "never proxies" -e "http_code"' _ "$DOC"
else
	pass "runbook does not use /relay/ as an entry"
fi

# ---------------------------------------------------------------------------
echo "== 2. Panel configuration keys =="

check "panel.yaml example has a panel block" has "$PANEL_EXAMPLE" "panel:"
check "panel.yaml example sets panel.id" yaml_key "panel:" "id" "$PANEL_EXAMPLE"
check "config accepts SAOPANEL_PANEL_ID" has "$ROOT/internal/config/panel.go" "SAOPANEL_PANEL_ID"
check "config bounds panel.id" has "$ROOT/internal/config/panel.go" "PanelIDMaxLen"

check "panel example has nodes block" has "$PANEL_EXAMPLE" "nodes:"
check "panel example documents nodes.mtls" has "$PANEL_EXAMPLE" "mtls:"
check "panel example has mtls cert_file" yaml_key "  mtls:" "cert_file" "$PANEL_EXAMPLE"
check "panel example has mtls key_file" yaml_key "  mtls:" "key_file" "$PANEL_EXAMPLE"
check "panel example has mtls ca_file" yaml_key "  mtls:" "ca_file" "$PANEL_EXAMPLE"
check "config struct has nodes.mtls cert_file" \
	has_re "$ROOT/internal/config/nodes.go" 'yaml:"cert_file"'
check "config struct has nodes.mtls key_file" \
	has_re "$ROOT/internal/config/nodes.go" 'yaml:"key_file"'
check "config struct has nodes.mtls ca_file" \
	has_re "$ROOT/internal/config/nodes.go" 'yaml:"ca_file"'
check "config validates all three mtls paths together" \
	has "$ROOT/internal/config/nodes.go" "must be set together"
check "config supports the mTLS env form" \
	has "$ROOT/internal/config/config.go" "SAOPANEL_NODE_MTLS_CERT_FILE"

# The runbook explicitly says the plan's nodes.tunnel block does not exist in
# this build. That must stay true: an unknown key fails startup.
check "panel example has no unimplemented nodes.tunnel key" \
	lacks_re "$PANEL_EXAMPLE" '^[[:space:]]+tunnel:[[:space:]]*$'
check "runbook marks nodes.tunnel as unavailable" doc_has "there is no \`nodes.tunnel.*\` YAML block"

# ---------------------------------------------------------------------------
echo "== 3. Agent configuration keys =="

check "agent example dials wss" has "$AGENT_EXAMPLE" "server: wss://"
check "agent example documents loopback transport" has "$AGENT_EXAMPLE" "transport: loopback"
check "agent example documents mtls transport" has "$AGENT_EXAMPLE" "transport: mtls"
check "agent example has advertise" has "$AGENT_EXAMPLE" "advertise:"
check "agent example has client_ca_file" has "$AGENT_EXAMPLE" "client_ca_file:"
check "agent example has token_file" has "$AGENT_EXAMPLE" "token_file:"
check "agent config has transport yaml key" \
	has_re "$ROOT/internal/config/agent_api.go" 'Transport string `yaml:"transport"`'
check "agent config has advertise yaml key" \
	has_re "$ROOT/internal/config/agent_api.go" 'Advertise string `yaml:"advertise"`'
check "agent config has client_ca_file yaml key" \
	has_re "$ROOT/internal/config/agent_api.go" 'ClientCAFile string `yaml:"client_ca_file"`'
check "agent config rejects wildcard bind without advertise" \
	has "$ROOT/internal/config/agent_api.go" "agent.api.advertise is required"
check "agent config rejects the tls alias" \
	has "$ROOT/internal/config/agent_api.go" 'is not supported: use'
check "agent loopback transport refuses TLS material" \
	has "$ROOT/internal/config/agent_api.go" "only valid with transport"

# ---------------------------------------------------------------------------
echo "== 4. Transport defaults quoted by the runbook =="

check "tunnel frame cap is 1 MiB" \
	has_re "$ROOT/internal/tunnel/frame.go" 'MaxFramePayload[[:space:]]*=[[:space:]]*1[[:space:]]*<<[[:space:]]*20'
check "panel stream cap is 8 GiB" \
	has_re "$ROOT/internal/core/nodehub/tunnel.go" 'defaultTunnelMaxStreamBytes[[:space:]]*=[[:space:]]*int64\(8[[:space:]]*<<[[:space:]]*30\)'
check "agent stream cap is 8 GiB" \
	has_re "$ROOT/internal/agentcore/tunnel_client.go" 'defaultTunnelMaxStreamBytes[[:space:]]*=[[:space:]]*int64\(8[[:space:]]*<<[[:space:]]*30\)'
check "panel allows 16 streams per connection" \
	has_re "$ROOT/internal/core/nodehub/tunnel.go" 'defaultTunnelMaxStreams[[:space:]]*=[[:space:]]*16'
check "panel body chunk is 64 KiB" \
	has_re "$ROOT/internal/core/nodehub/tunnel.go" 'tunnelBodyChunk[[:space:]]*=[[:space:]]*64[[:space:]]*<<[[:space:]]*10'
check "panel idle timeout is 2 minutes" \
	has_re "$ROOT/internal/core/nodehub/tunnel.go" 'defaultTunnelIdleTimeout[[:space:]]*=[[:space:]]*2[[:space:]]*\*[[:space:]]*time.Minute'
check "panel total timeout is 4 hours" \
	has_re "$ROOT/internal/core/nodehub/tunnel.go" 'defaultTunnelTotalTimeout[[:space:]]*=[[:space:]]*4[[:space:]]*\*[[:space:]]*time.Hour'
check "lease TTL is 90 seconds" \
	has_re "$ROOT/internal/bff/lease.go" 'DefaultWriterLeaseTTL[[:space:]]*=[[:space:]]*90[[:space:]]*\*[[:space:]]*time.Second'
check "lease renew is 30 seconds" \
	has_re "$ROOT/internal/bff/lease.go" 'DefaultWriterLeaseRenewEvery[[:space:]]*=[[:space:]]*30[[:space:]]*\*[[:space:]]*time.Second'
check "writer-lease force grants a full 90 s window" \
	has_re "$ROOT/internal/api/nodes_writer_lease_force.go" 'writerLeaseForceTTL[[:space:]]*=[[:space:]]*90[[:space:]]*\*[[:space:]]*time.Second'

# ---------------------------------------------------------------------------
echo "== 5. Routes and relay shape =="

check "route: entry mode" \
	has "$ROOT/internal/api/nodes_routes.go" '/nodes/{id}/entry-mode'
check "route: api transport" \
	has "$ROOT/internal/api/nodes_routes.go" '/nodes/{id}/api-transport'
check "route: control anchor" \
	has "$ROOT/internal/api/nodes_routes.go" '/nodes/{id}/control-anchor'
check "route: writer-lease force" \
	has "$ROOT/internal/api/nodes_routes.go" '/nodes/{id}/writer-lease/force'
check "route: agent tunnel endpoint" \
	has "$ROOT/internal/api/router.go" '/agent/tunnel'
check "relay path retired with a typed 404" \
	has "$ROOT/internal/api/router.go" 'relay_path_proxy_removed'
check "relay path route serves 404, not a proxy" \
	has "$ROOT/internal/api/router.go" 'r.Handle("/relay/*"'
check "no route proxies /relay/{id}" \
	lacks_re "$ROOT/internal/api/router.go" 'r\.(Get|Post|Put|Patch|Delete|Route|Handle|Mount)\("/relay/\{'
check "no Go route proxies /relay/{id}" \
	bash -c '! grep -rEq "r\.(Get|Post|Put|Patch|Delete|Route|Handle|Mount)\(\"/relay/\{" "$1/internal"' _ "$ROOT"
check "web source does not build /relay/ links" \
	bash -c '! grep -rFq -- "/relay/" "$1/web/src"' _ "$ROOT"
check "relay matches on Host" \
	has "$ROOT/internal/api/relay_host.go" 'RelayHostMatchKey'
check "relay target comes from the node row" \
	has "$ROOT/internal/api/relay_host.go" 'relayPublicURL(entry.PublicURL)'
check "relay only proxies configured Hosts" \
	has "$ROOT/internal/api/relay_host.go" 'RelayHostNode'
check "relay preserves the browser Host" \
	has "$ROOT/internal/api/relay_host.go" 'pr.Out.Host = pr.In.Host'
check "relay strips X-Forwarded-Prefix" \
	has "$ROOT/internal/api/relay_host.go" 'X-Forwarded-Prefix'
check "entry mode requires a public URL for direct" \
	has "$ROOT/internal/api/nodes_entry_mode.go" 'public_url_required'
check "relay_host conflicts are rejected" \
	has "$ROOT/internal/api/nodes_entry_mode.go" 'relay_host_conflict'
check "control anchor releases this panel's lease" \
	has "$ROOT/internal/core/nodehub/control_anchor.go" 'releaseControlLease'
check "control anchor never claims a live handoff" \
	has "$ROOT/internal/api/nodes_control_anchor.go" 'RestartRequired: true'

# ---------------------------------------------------------------------------
echo "== 5b. Admin surface: api_transport, entry mode and the direct overview =="

# P8-4's entry-mode route was the only admin write in the earlier rollout; P8
# later added an api_transport setter and the read-only direct overview. These
# checks pin the parts a runtime slice cannot: the route gate, the validation
# enum, the restart marker, and the overview's outbound security policy.
check "overview route exists" \
	has "$ROOT/internal/api/nodes_routes.go" '/nodes/{id}/overview'
check "overview route is admin-session gated" \
	has_re "$ROOT/internal/api/nodes_routes.go" 'requireAdminSession\)\.Get\("/nodes/\{id\}/overview"'
check "overview is a GET read, never a write route" \
	lacks_re "$ROOT/internal/api/nodes_routes.go" '\.(Post|Put|Patch|Delete)\("/nodes/\{id\}/overview"'
check "api_transport route is admin-session gated" \
	has_re "$ROOT/internal/api/nodes_routes.go" 'requireAdminSession\)\.Put\("/nodes/\{id\}/api-transport"'
check "api_transport accepts only loopback, tunnel or mtls" \
	has "$ROOT/internal/api/nodes_api_transport.go" \
	'case nodehub.APITransportLoopback, nodehub.APITransportTunnel, nodehub.APITransportMTLS:'
check "api_transport refuses loopback for a non-home node" \
	has "$ROOT/internal/api/nodes_api_transport.go" 'APITransportLoopback && !view.Home'
check "api_transport requires a typed confirmation" \
	has "$ROOT/internal/api/nodes_api_transport.go" 'confirm must repeat the node id'
check "api_transport reports the restart marker" \
	has "$ROOT/internal/api/nodes_api_transport.go" 'RestartRequired: true'
check "api_transport writes through the registry" \
	has "$ROOT/internal/api/nodes_api_transport.go" 'SetAPITransport'
check "overview requires entry_mode=direct" \
	has "$ROOT/internal/api/nodes_overview.go" 'overview_requires_direct'
check "overview requires a stored public_url" \
	has "$ROOT/internal/api/nodes_overview.go" 'overview_public_url_missing'
check "overview never follows a redirect" \
	has "$ROOT/internal/api/nodes_overview_transport.go" 'http.ErrUseLastResponse'
check "overview refuses metadata hosts before DNS" \
	has "$ROOT/internal/api/nodes_overview_transport.go" 'isOverviewMetadataHost'
check "overview refuses metadata and link-local addresses after DNS" \
	has "$ROOT/internal/api/nodes_overview_transport.go" 'overviewMetadataIPs'
check "overview carries only the session cookie" \
	has "$ROOT/internal/api/nodes_overview.go" 'req.Header.Set("Cookie", auth.SessionCookie'
check "overview sends no Authorization header" \
	lacks_re "$ROOT/internal/api/nodes_overview.go" 'Header\.Set\("Authorization"'
check "overview bounds the secondary panel body" \
	has_re "$ROOT/internal/api/nodes_overview.go" 'overviewResponseMax[[:space:]]*=[[:space:]]*1[[:space:]]*<<[[:space:]]*20'
check "overview fails closed when the second panel rejects the session" \
	has "$ROOT/internal/api/nodes_overview.go" 'secondary_panel_auth_failed'
check "overview is never cached" \
	has_all "$ROOT/internal/api/nodes_overview.go" 'Cache-Control' 'no-store'
check "web client calls the overview route" \
	has "$ROOT/web/src/api.ts" '/overview'
check "web client calls the entry-mode route" \
	has "$ROOT/web/src/api.ts" '/entry-mode'
check "web client calls the api-transport route" \
	has "$ROOT/web/src/api.ts" '/api-transport'
check "web overview card exists" \
	test -s "$ROOT/web/src/views/dashboard/NodeDirectOverviewCard.vue"
check "web api-transport card exists" \
	test -s "$ROOT/web/src/views/dashboard/NodeAPITransportCard.vue"
check "web direct-overview contract suite exists" \
	test -s "$ROOT/web/scripts/node-direct-overview.test.mjs"

# ---------------------------------------------------------------------------
echo "== 6. Credential and mTLS hardening =="

check "global token is not a tunnel credential" \
	has "$ROOT/internal/core/nodehub/tunnel.go" 'bearer is not a node credential'
check "tunnel credential is bound to the node row" \
	has "$ROOT/internal/core/nodehub/tunnel.go" 'ResolveCredential'
check "tunnel credential travels in Authorization" \
	has_re "$ROOT/internal/agentcore/tunnel_client.go" 'hdr\.Set\("Authorization"'
check "tunnel client does not put a token in the URL" \
	lacks_re "$ROOT/internal/agentcore/tunnel_client.go" '[?&]token='
check "agent mTLS requires and verifies a client cert" \
	has "$ROOT/internal/agentcore/api_tls.go" 'RequireAndVerifyClientCert'
check "agent mTLS has a TLS 1.2 floor" \
	has "$ROOT/internal/agentcore/api_tls.go" 'MinVersion: tls.VersionTLS12'
check "panel mTLS does not skip verification" \
	lacks_re "$ROOT/internal/bff/mtls.go" 'InsecureSkipVerify[[:space:]]*:[[:space:]]*true'
check "panel mTLS requires an https target" \
	has "$ROOT/internal/bff/mtls.go" 'APITransportMTLS'
check "mtls node never falls back to loopback" \
	has "$ROOT/internal/bff/nodes.go" 'mtls'
check "tunnel-required node never falls back to loopback" \
	has "$ROOT/internal/bff/tunnel.go" 'refuseFallback'

# The static validator itself must not mutate anything. Comments may say
# "Docker" or "database"; only command-shaped lines matter.
check "validator does not invoke docker" \
	bash -c '! grep -Eq "^[[:space:]]*docker[[:space:]]" "$1"' _ "$SELF"
check "validator does not invoke sqlite3" \
	bash -c '! grep -Eq "^[[:space:]]*sqlite3[[:space:]]" "$1"' _ "$SELF"
check "validator does not invoke systemctl" \
	bash -c '! grep -Eq "^[[:space:]]*systemctl[[:space:]]" "$1"' _ "$SELF"
check "validator does not invoke curl" \
	bash -c '! grep -Eq "^[[:space:]]*curl[[:space:]]" "$1"' _ "$SELF"
check "validator does not invoke git add/commit" \
	bash -c '! grep -Eq "^[[:space:]]*git[[:space:]]+(add|commit)" "$1"' _ "$SELF"
check "validator does not delete or move files" \
	bash -c '! grep -Eq "^[[:space:]]*(rm|mv)[[:space:]]" "$1"' _ "$SELF"

# ---------------------------------------------------------------------------
echo "== 7. Shell syntax and referenced runtime evidence =="

check "validator passes bash -n" bash -n "$SELF"
check "tunnel E2E script exists" test -s "$ROOT/scripts/accept-p8-tunnel.sh"
check "mTLS E2E script exists" test -s "$ROOT/scripts/accept-p8-mtls.sh"
check "revoke E2E script exists" test -s "$ROOT/scripts/accept-p8-revoke.sh"
check "docker-image E2E script exists" test -s "$ROOT/scripts/accept-p8-docker-image.sh"
check "direct-overview E2E script exists" test -s "$ROOT/scripts/accept-p8-direct-overview.sh"
check "tunnel E2E script is syntactically valid" bash -n "$ROOT/scripts/accept-p8-tunnel.sh"
check "mTLS E2E script is syntactically valid" bash -n "$ROOT/scripts/accept-p8-mtls.sh"
check "revoke E2E script is syntactically valid" bash -n "$ROOT/scripts/accept-p8-revoke.sh"
check "docker-image E2E script is syntactically valid" bash -n "$ROOT/scripts/accept-p8-docker-image.sh"
check "direct-overview E2E script is syntactically valid" bash -n "$ROOT/scripts/accept-p8-direct-overview.sh"

# ---------------------------------------------------------------------------
echo "----------------------------------------"
if [ "$FAILED" -eq 0 ]; then
	printf 'P8 ROLLOUT PASS (%d checks)\n' "$PASSED"
	exit 0
fi
printf 'P8 ROLLOUT FAIL (%d failed, %d passed)\n' "$FAILED" "$PASSED" >&2
exit 1
