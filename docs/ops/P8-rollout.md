# P8 rollout and rollback

Status: rollout runbook. Code basis: the P8 implementation in this checkout
(tunnel, agent mTLS, Host-based Relay-Panel, direct entry, operational control
anchor, node writer lease/force). This document is the operator procedure; it
does not create DNS records, certificates or firewall rules.

Related material:

- `docs/plan/20-P8-跨主机多节点.md` — plan, frozen defaults and failure modes.
- `docs/design/agent-transport.md` — transport contract: tunnel frames, mTLS,
  Host relay, direct overview, limits and auth boundaries.
- `docs/evidence/P8-6-tunnel-e2e.md` — tunnel behaviour that is already proven.
- `docs/evidence/P8-6-mtls-e2e.md` — mTLS cuts and negative TLS checks.
- `docs/evidence/P8-6-cert-reload-e2e.md` — real-process cert/key/CA rotation
  with no restart (the evidence behind §1.3).
- `docs/evidence/P8-4b2b-relay-panel.md` — Host proxy and control-anchor
  semantics.
- `scripts/accept-p8-tunnel.sh`, `scripts/accept-p8-mtls.sh` — container E2E
  (Docker, test-only; not run by `accept-p8-rollout.sh`).
- `scripts/accept-p8-cert-reload.sh` — real panel/agent processes rotating
  mTLS files (no Docker, test-only; not run by `accept-p8-rollout.sh`).
- `scripts/accept-p8-rollout.sh` — static, read-only validation of this
  document and the code/config keys it depends on.

The runbook is written in the imperative. Anything marked **gap** is not
implemented in this build and must be decided or accepted before production.

## 0. Model and guardrails

### 0.1 Layers and their switches

| Layer | What it decides | How it is changed | Live effect |
|---|---|---|---|
| Node identity | Which node a socket is (`nct_`) | `POST /api/nodes/enroll`, `POST /api/nodes/{id}/rotate` | Agent restart / next dial |
| Control link | Which panel the agent dials (`server:`) | Agent config + restart | Immediate on reconnect |
| Data plane | How the panel reaches the agent API (`nodes.api_transport`) | Tunnel: automatic on first connect. Explicit: `PUT /api/nodes/{id}/api-transport` (loopback only for home; mTLS needs cert input) + agent restart | Agent restart for the listener switch; the row is live. Cert/key/CA replacement needs no restart (§1.3) |
| User entry | Where the browser goes (`entry_mode` + `relay_host` + `public_url`) | `PUT /api/nodes/{id}/entry-mode` | Immediate |
| Control anchor | Desired panel for the agent (`control_panel_id`) | `PUT /api/nodes/{id}/control-anchor` + agent restart | **Only after the agent restarts** |
| Writer lease | Which panel may mutate the node | Automatic on first write; `POST /api/nodes/{id}/writer-lease/force` for takeover | Immediate (TTL 90 s) |

The order is not cosmetic:

1. identity must be per-node before any cross-host traffic;
2. the control link and tunnel must be stable before user entry moves;
3. mTLS is a data-plane substitution, not a user entry;
4. entry mode does not move the anchor or the lease;
5. a control-anchor change is an **operational restart**, never an online
   migration. The API returns `restart_required: true` for that reason.

Frozen product invariant: `entry_mode=relay` means the agent's control anchor
is the master; `entry_mode=direct` means it is the secondary panel. The panel
does not enforce the pairing; this runbook does. Do not leave a node in
`relay` while its anchor is B, or `direct` while its anchor is A. That state is
not defined by the product even though the two endpoints allow it.

### 0.2 One node at a time

- Pick a canary that is **not** the panel's home node and carries no critical
  writes.
- Complete every step for that node, including a rollback drill, before the
  next node.
- The panel's own home node is last. It is the only node that may keep the
  panel-local global token and loopback transport; it is the escape hatch. The
  admin API enforces this: a `loopback` write for any non-home node answers
  `422 loopback_requires_home`, so a remote node cannot be pointed at the
  panel's own `127.0.0.1` by a stray click.
- Do not combine an entry-mode change, an mTLS cut and a control-anchor move
  in one maintenance window. Each has a different rollback.

### 0.3 Stop conditions

Stop the rollout and roll back the **last layer** (not the whole panel) when any
of these is true:

| Symptom | Meaning | First action |
|---|---|---|
| `agent tunnel connected` but `GET /api/nodes` still shows `api_transport=loopback` | The durable routing write failed; a panel restart could dial the node's own `127.0.0.1` on the panel host | Stop; fix the DB write (`persist node api transport failed` in the log) before any restart |
| `503 agent_api_unavailable` for a node that should be tunnel/mTLS | Transport fault, credential fault, or certificate fault | Read the transport-specific log line before changing anything |
| `agent tunnel required but not live; refusing loopback` for a node you expected to work | The node is tunnel-required and the tunnel is down; loopback is deliberately refused | Restore the tunnel; do not "fix" it by setting loopback |
| `401` / `403` immediately after a credential change | Wrong credential for this panel, revoked node, or epoch mismatch | Re-enroll at the correct panel; do not copy an `nct_` |
| Continuous `423 node_write_lease_conflict` with a holder you do not control | Another panel believes it owns the node | Wait for the 90 s TTL, or stop the holder; use force only as an incident action |
| `502 relay_panel_unreachable` or `relay-panel: upstream failed` | Master cannot reach B's `public_url` | Fix DNS/network/B listener; switch entry to direct only if B is independently reachable |
| TLS handshake errors or a bare `503` on every call to one node | Certificate SAN/CA/expiry or listener transport mismatch | Stop; run the negative checks in §3.2 before proceeding |
| The relay Host serves the master UI instead of B | `relay_host` not matched (DNS/Host header/proxy rewrite) or row cleared | Check `relay_host`, `Host` preservation and `public_url` |
| Disk on the node above 80% before a large transfer | The transfer may fail or fill the data tree | Free space or reschedule; do not start the transfer |

## 1. Preconditions

### 1.1 Panel identity

Every panel must have a stable, explicit, unique `panel.id`.

- `panel.id` is written to `node_writer_leases.holder_panel_id` and into every
  lease error/audit. It is never a node id.
- Empty `panel.id` falls back to the machine hostname. That is acceptable on a
  fixed host, **not** in a container where the hostname changes per recreate.
- Set it in `panel.yaml` (`panel.id: panel-a`) or `SAOPANEL_PANEL_ID`
  (environment wins). Allowed: letters, digits, `.`, `-`, `_`, max 128 bytes.
- It must be unique across panels that can write the same node. Two panels
  called `saopanel` make a lease holder indistinguishable.
- Keep it stable across restarts. Changing it is indistinguishable from a new
  panel: the old lease remains until its 90 s TTL expires, or it must be forced
  (`POST /api/nodes/{id}/writer-lease/force`).

Check at startup (`journalctl -u saopanel`):

```text
node write lease guard installed panel_id=panel-a ttl=1m30s renew_every=30s
```

Check from the API: every `writer_lease.holder_panel_id` is a panel id you
recognise, never a hostname that changes.

### 1.2 Per-panel node credentials (`nct_`)

- Each panel has its own `nodes` row and its own credential hash for a node.
  An `nct_` is valid only on the panel that issued it. Copying an `nct_` to a
  second panel does not enroll the node there.
- The panel's global node token (`<data_dir>/state/node.token`, copied to the
  home agent's `etc/agent/token`) is **panel-local**. It is not a node
  credential for `/agent/tunnel`; the tunnel endpoint refuses it with
  `401 unauthenticated` and the log line `agent tunnel rejected ... err="bearer
  is not a node credential"`.
- Every remote node must enroll and hold its own `nct_`. The home built-in
  agent is the only process allowed to keep the global token.
- A remote node must never receive a copy of the panel's `state/node.token`.
  If one exists, remove it and re-enroll before proceeding.

**Two files, two purposes.** The control credential is `-token-file` (stock
`/opt/saopanel/etc/agent/token`): `enr_` during enrollment, then the panel-issued
`nct_`. `agent.api.token_file` (stock `/opt/saopanel/etc/agent/api.token`) is the
local-admin bearer the agent's `/v1` API expects; on the panel's home node the
panel keeps its own readable copy at `etc/agent/api.token`. The tunnel proxy
overwrites the incoming `Authorization` with the node's API token, so never put
an `nct_` in `api.token` or an API token in the control file. A remote tunnel
node needs no panel-local `api.token`; the panel-only check in the tunnel E2E
depends on that.

Enrollment:

```http
POST /api/nodes/enroll
Content-Type: application/json
X-CSRF-Token: <session CSRF>

{"node_id":"node-b","name":"node-b","ttl_seconds":3600}
```

Response (plaintext token shown once):

```json
{"enrollment_id":"ne_...","token":"enr_...","node_id":"node-b","expires_at":"..."}
```

- `ttl_seconds` is optional; default 24 h, allowed 300–604800.
- The plaintext `enr_` is never logged or audited. Install it as the agent's
  control credential file: mode `0600`, owner `root:root`, parent `0700`, and
  never on a command line, in an environment variable, or in a URL.
- On the first `/agent` dial the agent sends `enr_`; the panel consumes it and
  returns the first `nct_` in `Welcome`. The agent writes the new credential
  atomically (`0600`) to the same `-token-file` path, replacing the `enr_`
  content.
- Replaying `enr_` fails (`enrollment_replayed`); issue a new enrollment
  instead of reusing the token.

Verify:

```bash
# Panel: one node row, online, active, credential prefix/epoch visible.
curl -fsS -b "$JAR" https://panel-a.example.com/api/nodes |
  jq '.nodes[] | select(.id=="node-b") |
      {presence,lifecycle,credential_prefix,credential_epoch,enrolled_at}'
```

Expected: `presence=online`, `lifecycle=active`, `credential_prefix` starts
`nct_`, `credential_epoch >= 1`.

Panel log (debug level):

```text
agent credential verified node=node-b epoch=1 status=current
```

Node check: the control token file is `0600`, its content is not `enr_`, and
the token appears in neither `ps` nor the agent log.

Rotation and revocation:

- `POST /api/nodes/{id}/rotate` returns the new token once; epoch increments.
  The previous generation remains valid for a 60 s overlap so a reconnect does
  not drop the node offline. Verify the epoch changed and the node reconnects.
- `POST /api/nodes/{id}/revoke` closes the live socket and refuses every
  generation. The next `/agent` or `/agent/tunnel` dial is `401`. Use this when
  a host is decommissioned or an `nct_` may have leaked.

### 1.3 CA and certificates

There are two independent trust directions; do not conflate them.

| Direction | Material | Owner | Used by |
|---|---|---|---|
| Panel verifies the agent's TLS server | `nodes.mtls.ca_file` (CA pool) | Panel config | Panel mTLS client |
| Agent verifies the panel's TLS client | `agent.api.client_ca_file` (CA pool) | Agent config | Agent mTLS listener |
| Agent's TLS server identity | `agent.api.cert_file` / `key_file`, SAN = the dialed name/IP | Agent host | Panel `https://` call |
| Panel's TLS client identity | `nodes.mtls.cert_file` / `key_file` | Panel host | Agent `RequireAndVerifyClientCert` |
| Relay-Panel user entry | Master TLS cert covering each `relay_host` | Master (or front proxy) | Browser |
| Direct user entry | B panel TLS cert covering its public URL | B (or front proxy) | Browser |

Rules:

- All private keys `0600`, owned by the process account; config files `0600`.
- No encrypted PEM at startup: the Go TLS loader used here expects an
  unencrypted key. Protect the file, not a passphrase.
- Both mTLS identities reload without a restart. Rotation here means an
  operator replacing files on disk; there is no issuance or renewal feature.
- The panel's node client reads `cert_file`, `key_file` and `ca_file` together
  on the first call to an `api_transport=mtls` node, then re-stats all three on
  every later mTLS call. If any `(mtime, size)` moved, the set is re-read,
  parsed as one unit and swapped; the call that noticed the change already uses
  the new identity. `systemctl reload saopanel` (SIGHUP) forces the read
  without waiting for a call.
- The agent re-stats the same triple (`client_ca_file` in place of `ca_file`)
  on every TLS handshake, so a changed file is served on the next handshake;
  `systemctl reload saopanel-agent` (SIGHUP) forces the read. Every shipped
  unit carries `ExecReload=/bin/kill -HUP $MAINPID`, and both daemons consume
  SIGHUP even with no mTLS identity, so `reload` never becomes a
  restart-by-signal.
- An established connection keeps the certificate it negotiated. Only a new
  handshake gets the new material; idle keep-alive connections are not
  re-handshaked (the panel closes its idle client connections when it swaps,
  and an in-flight request finishes on the old certificate). There is no
  connection draining or forced close-all.
- A bad replacement never takes the listener down and never becomes plaintext.
  The agent keeps the previous certificate and client CA, logs
  `agent API TLS reload failed; keeping the previous certificate and client CA`
  (SIGHUP variant: `agent API TLS reload failed; previous certificate remains
  active`) and retries on the next handshake. The panel fails **closed**: the
  call that read the broken set answers `503 agent_api_unavailable`
  (`panel mTLS client reload failed; mTLS calls fail closed until the files
  parse`) and the next call retries; it never keeps authenticating with the
  stale certificate. A bad initial set is stricter still: it fails
  `NewAPIServer`, so the agent does not start a listener without a client CA.
- `panel_tls` still requires a restart. The panel's own HTTPS/browser listener
  loads its pair at startup (with its own permission check); SIGHUP does not
  reload it, and replacing that certificate requires a panel restart.
- CA overlap window. A CA file may hold several certificates, so a trust-root
  change is staged: write a bundle with the **old and new** roots to both
  `client_ca_file` (agent) and `nodes.mtls.ca_file` (panel), reload both, roll
  the agent server certificate and the panel client certificate onto the new
  root, then remove the old root and reload again. Trust is per handshake and
  all-or-nothing: replacing the file with the new root immediately stops
  trusting every peer that still presents a certificate chaining to the old
  root (`unknown ca` at the handshake, `503` on the panel). Do not remove the
  old root before its holders are rolled unless that outage is accepted.
- `(mtime, size)` is a change signal, not a content hash. A replacement that
  preserves both for all three files is invisible to the automatic check: send
  SIGHUP (`systemctl reload`) after such a restore. There is no inotify watch,
  no periodic re-read and no content hash; a half-written set fails as a whole
  because all three files are read before anything is swapped.
- No issuance, ACME, CRL or OCSP. The panel and agent never mint, renew, revoke
  or check revocation of a certificate: no serial allowlist, no per-node client
  identity, no expiry watcher. Rotation is the operator procedure above;
  revocation means removing a root from the CA bundle. Expiry surfaces as a
  handshake failure and a `503`; there is no plaintext fallback.
- Tests: `internal/agentcore/api_mtls_reload_test.go` (next-handshake swap of
  server cert and client CA, `ReloadTLS`, old CA rejected, bad files keep the
  previous identity), `internal/bff/mtls_reload_test.go` (next-call swap,
  `ReloadMTLS`, broken files `503` instead of a stale certificate),
  `cmd/agent/tls_reload_test.go` (one SIGHUP = one reload; a loopback listener
  does not reload). The real-process no-restart proof is
  `docs/evidence/P8-6-cert-reload-e2e.md` (`scripts/accept-p8-cert-reload.sh`,
  no Docker).
- Do not use `InsecureSkipVerify` or a "temporarily accept any certificate"
  workaround. The code has no such switch.

Expiry and SAN checks:

```bash
openssl x509 -in agent-api.crt -noout -dates -ext subjectAltName
openssl x509 -in agent-api.crt -noout -checkhost node-b.example.com
openssl x509 -in relay.pem -noout -checkhost relay-b.example.com
openssl verify -CAfile agent-ca.crt agent-api.crt
openssl verify -CAfile panel-ca.crt panel-client.crt
```

### 1.4 DNS and relay hosts

- The master's own hostname must resolve and its certificate must cover it.
- `relay_host` is a bare DNS host or `host:port`: lowercase, no scheme, no
  path, query, fragment, userinfo, whitespace or IP literal. It is unique per
  panel database (partial unique index); two nodes cannot own the same Host.
- DNS for each `relay_host` must point at the master (A/AAAA or CNAME), or at a
  front proxy that forwards the original `Host` to the master. If the proxy
  rewrites `Host` to the master's own name, the relay never matches.
- TLS must cover every `relay_host`. A wildcard certificate
  (`*.relay.example.com`) covers exactly one label; it does not cover
  `a.b.relay.example.com`. DNS wildcards do not configure the panel: each Host
  must also be saved on a node row.
- `public_url` is an absolute `http(s)` URL with a host, no credentials, no
  query and no fragment.
  - For Relay-Panel it is the **target** of the proxy (B's panel origin, often
    a private address such as `http://10.0.0.12:8080`), not the relay Host.
  - For direct it is the URL users open (B's public origin).
- B's panel must treat the relay Host as its canonical public origin
  (absolute links, cookie scope, CSRF). Otherwise B generates links to its
  internal target.
- Master and B must use **host-only cookies**. Do not set
  `Domain=.example.com`; two panels under one parent domain would overwrite
  each other's session/CSRF cookies.

Checks:

```bash
getent hosts relay-b.example.com
openssl s_client -connect relay-b.example.com:443 \
  -servername relay-b.example.com </dev/null 2>/dev/null |
  openssl x509 -noout -checkhost relay-b.example.com
curl -fsS -D- -o /dev/null https://relay-b.example.com/api/auth/session
```

The last response must be B's session JSON and B's `Set-Cookie`, not the
master's.

### 1.5 Firewall

| Source | Destination | Port/protocol | Purpose | Notes |
|---|---|---|---|---|
| Node | Master | TCP 443 outbound | WSS `/agent` + `/agent/tunnel` | No inbound agent port is needed for the tunnel |
| Panel | Node | TCP 7443 (or chosen) inbound on node | mTLS data plane | Allow only panel IPs; never expose to the internet |
| User | Master | TCP 443 inbound | Panel UI + Relay-Panel Hosts | Master entry gate still applies to its own Host |
| User | B panel | TCP 443 inbound | Direct entry / Relay-Panel B origin | B has its own login/RBAC |
| Master | B panel | TCP B panel port | Relay-Panel `public_url` | Private network preferred |
| Node | DNS/NTP | UDP/TCP 53, UDP 123 | Name resolution, clock | Clock skew breaks certificate validity |

Rules:

- Default-deny inbound on nodes. The tunnel's whole point is that the node
  needs no inbound port.
- Inbound mTLS 7443 is a deliberate hole: restrict it to the panel's egress
  addresses and keep it closed when mTLS is not in use.
- Do not publish `0.0.0.0:7443` to the internet, even with mTLS. mTLS is
  machine authentication, not a substitute for network policy.
- Block outbound plaintext HTTP from the panel to remote nodes, and block
  port 80 inbound on the panel; the only cross-host panel links allowed are
  `wss://` (tunnel) and `https://` (mTLS/relay target).

Checks:

```bash
# On the node: only loopback API when the tunnel is the data plane.
ss -ltnp | grep -E ':(7443|8080)\b' || true
# On the panel: the node has no reachable inbound agent port for tunnel mode.
nc -vz -w 3 node-b.example.com 7443   # expected: refused/timeout in tunnel mode
# On the node: outbound WSS path works.
curl -sS -o /dev/null -w '%{http_code}\n' https://panel-a.example.com/healthz
```

### 1.6 TLS SANs and advertised addresses

- With `agent.api.transport: mtls`, `agent.api.listen` may bind a routable
  address. If it binds `0.0.0.0`/`[::]` (or only a port), `advertise` is
  **required**; startup fails otherwise. `0.0.0.0` is not a dialable target.
- `advertise` is `host:port` or an `https://host[:port]` URL. It must not carry
  a path, query, fragment, userinfo, or a wildcard host. It does not change the
  bind address.
- The agent's server certificate SAN must contain exactly the host in
  `advertise` (DNS name or IP). The panel dials the address persisted in
  `node_api_addrs` (the normalized `https://` origin from Hello).
  `GET /api/nodes` does not expose that address; inspect it read-only if
  needed: `sqlite3 /opt/saopanel/state/saopanel.db "SELECT addr FROM
  node_api_addrs WHERE node_id='node-b';"`.
- With `transport: loopback`, `advertise` must still be loopback and `http`.
- The tunnel does not use `advertise`; it dials the panel's `server:` URL and
  proxies to the actual bound loopback address.

Checks:

```bash
# Panel row: transport and anchor (the dialed addr lives in node_api_addrs).
curl -fsS -b "$JAR" https://panel-a.example.com/api/nodes |
  jq -r '.nodes[] | select(.id=="node-b") | [.api_transport,.control_panel_id] | @tsv'
# From the panel host:
openssl s_client -connect node-b.example.com:7443 \
  -servername node-b.example.com -CAfile agent-ca.crt </dev/null 2>/dev/null |
  openssl x509 -noout -checkhost node-b.example.com
```

### 1.7 Backup before changing anything

Back up the panel database, panel config/secrets and the node's agent identity.
A rollback that restores code but not the `nodes` row is not a rollback: the
`api_transport`, `entry_mode`, `relay_host`, `control_panel_id` and leases live
in the database.

Panel (online, SQLite backup API):

```bash
install -d -m 0700 "/root/p8-backup/$(date +%F)"
sqlite3 /opt/saopanel/state/saopanel.db \
  ".backup '/root/p8-backup/$(date +%F)/saopanel.db'"
sqlite3 "/root/p8-backup/$(date +%F)/saopanel.db" 'PRAGMA integrity_check;'
tar -C /opt/saopanel -czf "/root/p8-backup/$(date +%F)/panel-etc.tgz" \
  etc/panel.yaml etc/agent state/secrets state/certs
sha256sum /root/p8-backup/$(date +%F)/* > /root/p8-backup/$(date +%F)/SHA256SUMS
chmod -R go-rwx /root/p8-backup
```

If `sqlite3` is not installed, stop the panel and copy
`state/saopanel.db`, `state/saopanel.db-wal` and `state/saopanel.db-shm`
together; a copy of only the main file can be stale or inconsistent. Verify on
a spare host with `PRAGMA integrity_check` before relying on it.

Node:

```bash
tar -C /opt/saopanel -czf "/root/p8-backup/node-b-agent.tgz" \
  etc/agent agent.id 2>/dev/null || true
```

The backup contains credential hashes and possibly plaintext node credentials:
keep it `0600`, off the panel's data disk, and treat it as a secret. Restoring
an old database can revive a revoked credential or an old lease; rotate and
re-check after any restore.

Restore drill (before production): start a spare panel with the restored DB and
config, confirm `GET /api/nodes` lists the expected rows and one node read
succeeds. Do not drill on the production panel.

### 1.8 Precondition gate

| # | Check | Expected |
|---|---|---|
| 1 | `panel.id` set, unique, stable | Startup log shows the chosen id; no two panels share it |
| 2 | Node has its own `nct_`; global token absent on the node | `credential_prefix=nct_`, epoch ≥ 1; node token file is not the panel's `state/node.token` |
| 3 | CA/certs valid for both directions | `openssl verify` succeeds; SAN matches `advertise`/relay Host |
| 4 | DNS and TLS for every relay Host | `getent hosts` → master; `-checkhost` matches; B answers on the Host |
| 5 | Firewall matches §1.5 | Node outbound 443 works; inbound 7443 closed unless mTLS; no inbound agent port for tunnel |
| 6 | `server:` uses `wss://` for every remote node | No `ws://` on a remote host; port 80 blocked |
| 7 | Backup verified | `.backup`/copy + `integrity_check` + checksum, stored off-box |
| 8 | Maintenance window and rollback owner | Named operator, canary node, stop conditions understood |

## 2. Per-node migration order

### 2.1 Step 1 — enroll nct, stop global-token use

1. Get the node id (`agent.id`, or the panel's node row). Enrollment is bound
   to that id; a mismatch is refused and the token is not consumed.
2. As an administrator, `POST /api/nodes/enroll` (§1.2). Move `enr_` to the
   node through a root-only file, not argv/env/URL.
3. Remove any copy of the panel's `state/node.token` from the node.
4. Restart the agent. It sends `enr_` on `/agent`, receives `nct_` in
   `Welcome`, writes the credential file atomically (`0600`), and reconnects.
5. Verify the panel row (`presence=online`, `lifecycle=active`,
   `credential_prefix=nct_`, `credential_epoch>=1`) and the panel debug line
   `agent credential verified ... status=current`.
6. Verify the negative: the panel's global token must be refused by
   `/agent/tunnel` (`401`, `bearer is not a node credential`). Do not use the
   global token as a fallback for a remote node.

Gate: 10 minutes stable, no `agent rejected` / `401` lines, no global token on
the node.

### 2.2 Step 2 — tunnel first (Relay-Agent)

The tunnel is the first data plane because it needs only outbound WSS from the
node; it proves the cross-host path before any user entry moves.

1. Agent `server: wss://panel-a.example.com/agent` (panel hostname covered by
   the panel certificate). Keep `agent.api.transport: loopback` and
   `listen: 127.0.0.1:7443`.
2. Restart the agent. Expected agent log:

   ```text
   agent tunnel started url=wss://panel-a.example.com/agent/tunnel api_addr=http://127.0.0.1:7443
   ```

3. Expected panel log:

   ```text
   agent tunnel connected node=node-b remote=<ip:port>
   ```

4. The first successful connection writes `nodes.api_transport=tunnel`. Verify:

   ```bash
   curl -fsS -b "$JAR" https://panel-a.example.com/api/nodes |
     jq '.nodes[] | select(.id=="node-b") |
         {presence,api_transport,entry_mode,public_url,relay_host,control_panel_id}'
   ```

   Expected: `api_transport=tunnel`, `entry_mode=relay`, `public_url=""`,
   `relay_host=""` (Relay-Agent). A relay row with a `relay_host` is
   Relay-Panel and is a later step; do not set it yet.

5. Verify the data path with a node-only read, not just presence:

   ```bash
   curl -fsS -b "$JAR" \
     "https://panel-a.example.com/api/nodes/node-b/v1/files/content?path=/etc/saopanel-node-marker"
   ```

   Expected `200` and the marker bytes. Panel debug:

   ```text
   agent tunnel response node=node-b status=200
   ```

6. Prove the node has no inbound data-plane port in tunnel mode: from the
   panel, `nc -vz node-b 7443` must fail/refuse. The tunnel is outbound-only.

7. Stability drill (on the canary):
   - restart the agent: panel logs `agent tunnel disconnected` then
     `agent tunnel connected`; the same `nct_`/epoch is reused; no
     re-enrollment; the read works again;
   - restart the panel: both links reconnect, `api_transport=tunnel` persists,
     the read works;
   - stop the agent: the same read answers `503 agent_api_unavailable`, with
     `agent tunnel required but not live; refusing loopback` and **no**
     loopback answer; start the agent and confirm recovery.

Gate: 30 minutes stable, one agent restart, one panel restart, one large
download (within the endpoint limits in §6), one SSE log tail
(`/v1/logs/tail/stream`).

### 2.3 Step 3 — confirm `api_transport=tunnel`; mTLS only when ready

#### 2.3.1 Confirm the durable routing decision

The tunnel endpoint, not an operator API, writes `api_transport=tunnel`
(`internal/core/nodehub/tunnel_transport.go`). There is no admin endpoint to
set it in this build.

- If `agent tunnel connected` is present but the row still says `loopback`, the
  durable write failed. Look for `persist node api transport failed` in the
  panel log. Stop: a panel restart could then treat the node as loopback and
  dial that node's own `127.0.0.1:7443` inside the panel host.
- Once the row is `tunnel` (or `mtls`), the panel never falls back to loopback.
  Tunnel down is `503`, not a silent retry.
- There is no per-node "set tunnel" API. Do not add a `nodes.tunnel` YAML block:
  unknown keys fail startup in this build, and the plan's per-node overrides
  are not implemented (§6.1).

#### 2.3.2 mTLS cutover — only when inbound and certificates are ready

Use mTLS only when the tunnel is unavailable/latency-bound, or policy requires
the panel to call the agent directly. It is a **data-plane substitution**, not a
user entry mode. It requires:

- inbound TCP 7443 (or chosen port) on the node, restricted to the panel;
- an agent server certificate whose SAN is the advertised name;
- a panel client certificate signed by the agent's `client_ca_file`;
- the panel's `nodes.mtls` CA pool trusting the agent certificate;
- a maintenance window: the node is unavailable between the agent restart and
  the row flip.

Order (one node):

1. Panel: configure the client identity and restart once so `nodes.mtls` is
   loaded. No behavior changes for tunnel nodes yet. The three files themselves
   are read lazily and reload without a restart afterwards (§1.3).

   ```yaml
   nodes:
     mtls:
       cert_file: /opt/saopanel/state/secrets/panel-mtls.crt
       key_file: /opt/saopanel/state/secrets/panel-mtls.key
       ca_file: /opt/saopanel/state/secrets/agent-ca.crt
   ```

   Environment form: `SAOPANEL_NODE_MTLS_CERT_FILE`, `_KEY_FILE`, `_CA_FILE`.
   All three or none; a partial block fails the load. Verify the panel log
   `node mTLS client configured; certificate loads on the first mtls call`.

2. Agent: switch the listener and restart.

   ```yaml
   agent:
     api:
       enabled: true
       transport: mtls
       listen: "0.0.0.0:7443"
       advertise: node-b.example.com:7443
       token_file: /opt/saopanel/etc/agent/api.token
       cert_file: /opt/saopanel/etc/agent/api.crt
       key_file: /opt/saopanel/etc/agent/api.key
       client_ca_file: /opt/saopanel/etc/agent/panel-ca.crt
   ```

   Expected agent log:

   ```text
   agent HTTP API listening addr=0.0.0.0:7443 transport=mtls url=https://node-b.example.com:7443
   agent tunnel disabled reason="agent.api.transport=mtls"
   ```

   The tunnel drops here, and the node's calls are `503` until the row flips.
   This is expected, not a reason to revert the row.

3. Negative checks from the panel host, before the row flip:

   ```bash
   # Plain HTTP must not reach an API body (Go returns 400).
   curl -sS -o /dev/null -w '%{http_code}\n' http://node-b.example.com:7443/v1/health
   # No client certificate: TLS alert "certificate required".
   curl -sS --cacert agent-ca.crt https://node-b.example.com:7443/v1/health
   # Wrong CA/client: TLS alert "unknown ca" (or handshake failure).
   curl -sS --cacert agent-ca.crt --cert rogue.crt --key rogue.key \
     https://node-b.example.com:7443/v1/health
   # Trusted client certificate: TLS succeeds, bearer gate still answers 401.
   curl -sS --cacert agent-ca.crt --cert panel-mtls.crt --key panel-mtls.key \
     https://node-b.example.com:7443/v1/health
   ```

   Expected: `400`/no API body, `certificate required`, `unknown ca`, `401`.
   mTLS is machine identity, not authorization; the bearer/approval rules still
   apply.

4. On A (admin), record the desired data plane through the same validated
   store the panel uses:

   ```bash
   curl -sS -X PUT https://panel-a.example.com/api/nodes/node-b/api-transport \
     -H 'Content-Type: application/json' --cookie panel-session.txt \
     -H "X-CSRF-Token: $CSRF" \
     -d '{"transport":"mtls","confirm":"node-b"}'
   ```

   Expected: `200` with `"restart_required":true` and
   `node.api_transport="mtls"`; the audit line is
   `audit_event=node.api_transport previous_transport=tunnel transport=mtls`.
   A `422 loopback_requires_home` is impossible here (`mtls`), and a `404`
   means the node id is wrong: do not restart on that answer. The endpoint
   does not verify certificates and does not touch entry_mode, the control
   anchor or the writer lease.

   If the panel is already stopped, the equivalent SQL is the last resort;
   it bypasses the API validation and is only for recovery:

   ```bash
   sqlite3 /opt/saopanel/state/saopanel.db \
     "UPDATE nodes SET api_transport='mtls',
        updated_at=strftime('%Y-%m-%dT%H:%M:%SZ','now')
      WHERE node_id='node-b';
      SELECT node_id, api_transport FROM nodes WHERE node_id='node-b';"
   ```

   The `SELECT` must return exactly one row with `mtls`.

5. No further panel restart is needed: step 1's restart only loaded the
   `nodes.mtls` config and step 2's restart enabled the agent listener.
   Replacing `cert_file`/`key_file`/`ca_file` after this row flip needs no
   restart in either process (§1.3). Verify `api_transport=mtls`, the
   `node_api_addrs.addr` row is the advertised `https://` origin, a read is
   `200`, and the panel debug line is
   `agent mtls response addr=https://node-b.example.com:7443 ... status=200`.
   There must be no tunnel connection for this node.

6. Restart drill: restart the agent with the same certs; the panel read still
   works after the listener is back; no re-enrollment. That restart proves
   recovery, not rotation: certificate replacement needs no restart on either
   side (§1.3). The rotation drill is replacing the files and sending SIGHUP —
   the old connections may keep the old session until they close, so verify on
   a fresh handshake.

Gate: 30 minutes stable and the four negative TLS checks pass. If any negative
check returns an API body or `200`, stop: the listener is not enforcing mTLS.

### 2.4 Step 4 — user entry: `entry_mode`, `relay_host`, `public_url`

Entry semantics (one entry per node):

| `entry_mode` | `relay_host` | `public_url` | Meaning |
|---|---|---|---|
| `relay` | empty | empty (cleared) | Relay-Agent: users only open the master |
| `relay` | set | required | Relay-Panel: users open `https://<relay_host>/`; master proxies to B |
| `direct` | ignored/cleared | required | Direct: users open B's public URL |

API:

```http
PUT /api/nodes/node-b/entry-mode
Content-Type: application/json
X-CSRF-Token: <session CSRF>

{"mode":"relay","relay_host":"relay-b.example.com","public_url":"http://10.0.0.12:8080"}
```

or:

```json
{"mode":"direct","public_url":"https://panel-b.example.com"}
```

Expected response: `{"node":{...,"entry_mode":...,"public_url":...,"relay_host":...}}`.
Errors: `409 relay_host_conflict`, `422 public_url_required`,
`422 invalid_public_url`, `422 invalid_relay_host`, `422 invalid_entry_mode`,
`403` for a non-admin, `404 node_not_found`.

Pre-flight:

- Relay-Panel: DNS/TLS for `relay_host`; B reachable from the master at
  `public_url`; B configured with the relay Host as canonical origin; B has its
  own login/2FA; host-only cookies on both panels.
- Direct: B's public URL/TLS and login work **before** the switch. B must be
  the anchor if users need to write (§2.5); otherwise B is read-only.

Verify Relay-Agent:

- Node row: `entry_mode=relay`, `relay_host=""`, `public_url=""`.
- Users open only the master; no B URL is advertised for this node.

Verify Relay-Panel:

```bash
getent hosts relay-b.example.com                 # -> master IP
curl -fsS -D- -o /dev/null https://relay-b.example.com/api/auth/session
curl -sS -o /dev/null -w '%{http_code}\n' https://panel-a.example.com/relay/node-b/
```

Expected: B's session JSON and B's cookie; the retired path answers `404`
`relay_path_proxy_removed` and never proxies. The master log must not contain
`relay-panel: upstream failed`. The master's own entrance/CSRF/admin gate does
not apply to the relay Host; B's login is the gate there.

Verify direct:

- `https://panel-b.example.com/` serves B's login.
- If the old relay Host exists, it no longer proxies B; an unknown/retired Host
  falls through to the master's normal routing, not to B.
- Node row: `entry_mode=direct`, `relay_host=""`, `public_url=B`.
- If the anchor is still A, A continues to write through its tunnel and B is
  read-only. If the anchor is B, A's row goes offline in A's own roster, but A
  can still read B's live view with `GET /api/nodes/{id}/overview` (admin
  session, `entry_mode=direct`, read-only; see §7 table row 13 and
  `docs/evidence/P8-6-direct-overview-e2e.md`). That route needs the shared
  panel DB/auth key: a separate DB fails closed with
  `503 secondary_panel_auth_failed`.

Do not switch to direct before B's TLS works: you would remove the only working
entry. Do not set `relay_host` without also making DNS/TLS ready; the node card
would advertise a URL the browser rejects.

### 2.5 Step 5 — control-anchor restart

`PUT /api/nodes/{id}/control-anchor` records the **desired** panel and releases
the lease held by the panel serving the request. It never restarts or rebinds
the agent; the response always contains `restart_required: true`.

Request:

```http
PUT /api/nodes/node-b/control-anchor
Content-Type: application/json
X-CSRF-Token: <session CSRF>

{"panel_id":"panel-b","confirm":"node-b"}
```

Behaviour:

- `panel_id` must be non-empty; `confirm` must exactly repeat the node id.
- No lease: the desired panel is persisted.
- This panel holds the lease: it is released first, then persisted.
- Another panel holds a live lease: `423 node_write_lease_conflict` with
  `holder_panel_id`, `epoch`, `expires_at`; `control_panel_id` does not change.
- This panel's lease is expired: there is no live writer; the change proceeds.
- Audit: `node.control_anchor` with `node_id`, `panel_id`, previous value,
  `lease_released`, `restart_required: true`.

Procedure A (move A → B, e.g. relay → direct):

1. Quiesce writes/jobs on the node. On A, stop the panel gracefully (releases
   its held leases) or wait for the 90 s TTL. Verify A's `writer_lease` is
   absent or `expired:true`.

   ```bash
   curl -fsS -b "$JAR" https://panel-a.example.com/api/nodes |
     jq '.nodes[] | select(.id=="node-b") | .writer_lease'
   ```

2. On A (admin), `PUT /api/nodes/node-b/control-anchor` with
   `{"panel_id":"panel-b","confirm":"node-b"}`. Expect `200`,
   `restart_required:true`, and `node.control_panel_id=panel-b`.
   If `423`, stop/wait for the holder; do not force during a planned move.
3. B must already have its own node row and its own credential for the node
   (per-panel `nct_`; A's token is not valid on B). Enroll on B first if not.
4. On the node, change `server:` to B's WSS URL, install B's enrollment token
   (or B's issued `nct_` through the normal enrollment flow), restart the agent.
5. Verify: B logs `agent connected` and `agent tunnel connected`; A logs
   `agent disconnected`; B's row shows the node online with
   `control_panel_id=panel-b` and the expected `api_transport`; A's row shows
   offline. User entry follows §2.4.

Procedure B (move B → A):

1. On B, stop B's panel gracefully or wait 90 s; verify B's lease is gone.
2. On A, `PUT /api/nodes/node-b/control-anchor` with
   `{"panel_id":"panel-a","confirm":"node-b"}`; expect `200`.
3. On the node, set `server:` back to A's WSS URL. A's old `nct_` may still be
   valid if it was not revoked; if it was, enroll on A first. Restart the agent.
4. Verify A connected/tunnel, B disconnected, A's row online with
   `control_panel_id=panel-a`.

Common failures:

- `423`: the holder is still live. A planned move waits or stops the holder; it
  does not force.
- `200` but the agent still talks to the old panel: expected until the agent
  restarts. `control_panel_id` is desired state, not live state. Check
  `agent connected` on the target, not just the API response.
- `401` on the target: wrong panel's credential. Re-enroll at the target; do
  not copy an `nct_`.
- Both panels show the node online: impossible with a single control anchor;
  one is stale. Check the logs/timestamps and stop the old agent.

### 2.6 Step 6 — writer lease and force

Semantics (`internal/bff/lease_keeper.go`, `internal/core/nodehub/leases*.go`):

- A lease is acquired before the first mutating call (`POST`/`PUT`/`PATCH`/
  `DELETE`); `GET`/`HEAD` never acquire one.
- TTL 90 s, renew every 30 s. A successful write renews; an idle node's lease
  expires after 90 s.
- Graceful panel shutdown releases held leases. A crash leaves the row until
  TTL expiry.
- Conflict is `423 node_write_lease_conflict` with holder/epoch/expires.
- A repository failure is `503 node_write_lease_unavailable`: the panel cannot
  prove it may write; this is not a conflict.
- Force (`POST /api/nodes/{id}/writer-lease/force`, body
  `{"confirm":"node-b"}`) is the only path that moves a live lease. It uses the
  server's `panel.id` as the new holder, bumps the epoch, and audits
  `node.writer_lease_force` with previous holder/epoch. The previous holder's
  renew/release then fails.

Checks:

```bash
# After one write, and again after 31 s of no writes.
curl -fsS -b "$JAR" https://panel-a.example.com/api/nodes |
  jq '.nodes[] | select(.id=="node-b") |
      {presence, writer_lease}'
```

Expected after a write:

```json
{"presence":"online",
 "writer_lease":{"holder_panel_id":"panel-a","epoch":1,
                 "expires_at":"2026-12-07T02:20:00Z","expired":false}}
```

After 31 s, `expires_at` moves forward and `epoch` stays the same. After a
graceful stop, the `writer_lease` key is absent (released) or `expired:true`
(crash path). The next write acquires a new epoch.

Force procedure (incident only):

1. Confirm the old holder is dead/unreachable and no job is still writing.
2. As admin, `POST /api/nodes/node-b/writer-lease/force` with
   `{"confirm":"node-b"}`.
3. Response `{"lease":{"node_id":"node-b","holder_panel_id":"<this panel>",
   "epoch":<new>,"expires_at":"..."}}`. Audit has `previous_holder`,
   `previous_epoch`, `had_previous_row`.
4. The old panel's next renew logs `writer lease renewal failed; writes to the
   node stop`; its release logs `writer lease already belonged to another
   panel; not released`. Do not restart it and expect to write.

**Gap — cross-panel scope of the lease.** `node_writer_leases` lives in the
panel's SQLite database. Panels with separate `data_dir`/databases do not see
each other's lease row, so the 423 conflict is only enforceable when both
panels use the same lease store (or a future shared store). The supported
multi-panel shape in this build is one control anchor per node plus read-only
client credentials on the other panel. Do not enable writes from two panels with
separate databases and call the lease a cross-panel guarantee.

### 2.7 Per-node completion checklist

| # | Check | Evidence |
|---|---|---|
| 1 | Node enrolled with its own `nct_`; global token absent | `credential_prefix=nct_`, epoch ≥ 1; no `state/node.token` on the node |
| 2 | Control link + tunnel stable | `agent connected`, `agent tunnel connected`; one reconnect drill |
| 3 | `api_transport` matches the chosen plane | `tunnel` or `mtls`; no stale `loopback` |
| 4 | mTLS (if used) passes the negative checks | plain HTTP 400/no body; no cert → `certificate required`; rogue → `unknown ca`; trusted → 401 |
| 5 | Entry mode / Host / URL correct | `entry_mode`, `relay_host`, `public_url`; DNS/TLS/proxy checks |
| 6 | Control anchor matches the mode and is live | Target log `agent connected`; old panel `agent disconnected`; `control_panel_id` |
| 7 | Lease holder/epoch/expiry sane | `writer_lease`; no unexpected 423 |
| 8 | No credential in URL/logs/argv | log scan and `ps` check; only prefixes/hashes |
| 9 | Backup + rollback drill | Restore drill done; layer rollback chosen |
| 10 | 30–60 min stable | No 503/423/502 storm; no TLS errors |

## 3. Rollback by layer

Roll back one layer at a time, newest first. Take a fresh backup before a
rollback. If the database is inconsistent, restore the backup; do not hand-edit
rows while guessing.

### 3.1 tunnel → loopback (home node only)

**Why "home only":** for a remote node the persisted `node_api_addrs` address is that node's
own `127.0.0.1:7443`. Resolving it on the panel host reaches the panel's own
agent (or nothing), not the remote node. The code refuses the fallback for any
node that has ever tunneled or whose row is `tunnel`/`mtls`
(`TunnelRequired`/`fallbackAllowed`). Loopback is only a valid target when the
agent and panel share the host namespace and the node is the home node using
the panel-local global token.

Procedure:

1. Stop the home agent (or otherwise prevent it from reconnecting a tunnel).
   If it is the built-in agent using the global token, `/agent/tunnel` already
   refuses that credential; confirm in the log.
2. On A (admin), set the home row through the validated API. It accepts
   `loopback` only while this node is the home row:

   ```bash
   curl -sS -X PUT https://panel-a.example.com/api/nodes/<home-node-id>/api-transport \
     -H 'Content-Type: application/json' --cookie panel-session.txt \
     -H "X-CSRF-Token: $CSRF" \
     -d '{"transport":"loopback","confirm":"<home-node-id>"}'
   ```

   Expected: `200`, `restart_required=true`, audit
   `previous_transport=tunnel transport=loopback`. A non-home node answers
   `422 loopback_requires_home`: do not bypass that with SQL.
3. Stop and start the panel. The restart is required here because the
   in-memory `everTunneled` mark is what refuses the loopback fallback; a row
   change alone does not clear it.
4. Verify no `agent tunnel connected` line for the home node, and that the
   panel-local `etc/agent/api.token` exists.
5. Start the home agent with the panel's global token, not an `nct_`. Verify no
   `agent tunnel connected` line for the home node, and that the panel-local
   `etc/agent/api.token` exists.
6. Verify the home row: `api_transport=loopback`, `node_api_addrs.addr` is
   `http://127.0.0.1:7443`, a node read is `200`, and there is no
   `refusing loopback` line for it.

Failure mode: if the home agent is enrolled with an `nct_`, it will reconnect
the tunnel and re-mark `api_transport=tunnel`. Either accept the tunnel or
restore the pre-change database backup and re-provision the global token. Do
not run this procedure for a remote node.

### 3.2 mTLS → tunnel

Trigger: certificate expiry/rotation failure, handshake failures, or the mTLS
listener is no longer reachable. Tunnel is the fallback data plane.

Order matters because the row wins over the tunnel:

1. Agent: set `transport: loopback`, `listen: 127.0.0.1:7443`, remove
   `cert_file`/`key_file`/`client_ca_file` (loopback with TLS material fails
   startup), keep the control token. Restart. Expected:
   `agent HTTP API listening ... transport=loopback` and `agent tunnel started`.
2. Panel: `nodes.mtls` may stay (harmless for non-mTLS nodes) or be removed.
   Stop the panel so the registry reloads.
3. Set the row to `tunnel` (helper or SQL as in §2.3.2 step 4). Start the panel.
4. Verify: panel `agent tunnel connected`; row `api_transport=tunnel`; a read is
   `200`; no `agent mtls` debug line for this node; stop the agent and confirm
   `503 agent_api_unavailable` (no loopback fallback); start it and confirm
   recovery.

If the panel is started before the row flip, it still routes `mtls` to a
plaintext listener and answers `503`; that is expected, not a new fault. If the
tunnel cannot connect, the fallback is the previous image/database backup, not
remote loopback.

### 3.3 relay → direct

Trigger: relay Host DNS/TLS broken, relay path too slow, or B must become the
independent entry.

Preconditions: B's public URL/TLS and login work; if users need writes, B is
the anchor (separate §2.5 move). Direct without a working B removes the only
entry; do not do it.

1. `PUT /api/nodes/node-b/entry-mode` with
   `{"mode":"direct","public_url":"https://panel-b.example.com"}`.
   Expect `200`, `entry_mode=direct`, `relay_host=""`.
2. Verify:
   - `https://panel-b.example.com/` serves B's login;
   - the old relay Host no longer proxies B (it falls through to the master's
     normal routing/404, not to B);
   - A's row has `entry_mode=direct`, `relay_host=""`, `public_url=B`.
3. Writes: if A is still the anchor, A continues to write through its tunnel
   and B is read-only; if B is the anchor, A's row goes offline in A's own
   roster, and A reads B's live view through
   `GET /api/nodes/{id}/overview` (read-only, shared panel DB only; a separate
   DB answers `503 secondary_panel_auth_failed`).
4. Reverting this rollback: set `relay` + `relay_host` + `public_url` again and
   re-run the relay checks. DNS/TLS can stay in place while direct is active.

### 3.4 Control anchor revert

Use the reverse of §2.5; the endpoint is the same.

1. On the current anchor B: stop B gracefully (releases its lease) or wait
   90 s. Verify B's `writer_lease` is absent/expired.
2. On A: `PUT /api/nodes/node-b/control-anchor` with
   `{"panel_id":"panel-a","confirm":"node-b"}`. Expect `200`,
   `restart_required:true`; audit `node.control_anchor` with
   `lease_released`.
3. On the node: `server: wss://panel-a.example.com/agent`; install A's
   credential (re-enroll on A if it was revoked); restart.
4. Verify A `agent connected` + `agent tunnel connected`, B
   `agent disconnected`, A's row online with `control_panel_id=panel-a`, B's
   row offline. Confirm the user entry matches the frozen invariant
   (relay→A, direct→B).

If `423`: B still holds the lease. A planned revert waits/stops B; it does not
force. If the agent gets `401` on A: wrong panel's `nct_`; re-enroll.

### 3.5 Lease release

- **Graceful:** stop the holder panel (`systemctl stop saopanel`); shutdown
  releases its held leases. Verify `writer_lease` absent (or `expired:true`)
  and the log `writer lease released node=... epoch=...`.
- **Crash:** wait the 90 s TTL. Verify `expired:true`; the next write acquires
  a new epoch. Do not force while the old process might still be alive.
- **Force:** only after confirming the old holder is dead; §2.6. Verify the
  response and audit, and that the old holder's next renew fails.
- **503 `node_write_lease_unavailable`:** the lease store is unavailable; this
  is not a conflict and force will not help. Fix the database/process first.

### 3.6 Full node restore

Use when multiple layers are broken or the database is inconsistent.

1. Stop the agent and the panel.
2. Restore the panel database and config/secrets from §1.7; run
   `PRAGMA integrity_check` on the restored copy.
3. Restore the node's `etc/agent` (config, credential, API token) and
   `agent.id`; restore certificates.
4. Start the panel, then the agent. `api_transport`, `entry_mode`,
   `relay_host`, `control_panel_id` and leases revert with the database.
5. Re-run §2.7. If the backup predates the node's enrollment, re-enroll;
   restoring an old credential can revive one that was revoked. Rotate after a
   restore.

### 3.7 Rollback decision table

| Symptom | Layer | Action | Verify |
|---|---|---|---|
| Tunnel down / repeated `tunnel down` | Data plane | Fix network/panel, or mTLS if ready; remote loopback is not an option | `agent tunnel connected`; read 200; tunnel-down 503 |
| mTLS handshake/expiry | Data plane | §3.2 mTLS → tunnel | `api_transport=tunnel`; read 200; no `agent mtls` line |
| Relay Host 502/404/DNS/TLS | User entry | §3.3 relay → direct (only if B works) | B login via its own URL; old Host not proxying |
| Anchor moved to the wrong panel | Control anchor | §3.4 revert + agent restart | Target `agent connected`; old `agent disconnected` |
| Lease stuck with a dead holder | Writer lease | Wait 90 s, then force if the holder is dead | New holder/epoch; old renew fails |
| Panel DB/rows inconsistent | Whole node | §3.6 restore | Full §2.7 checklist |

## 4. Observability

This build has no Prometheus endpoint and no dedicated P8 dashboard. The
signals are the panel/agent structured logs, the audit lines, and
`GET /api/nodes`. Build alerts from those.

Some lines below are `debug` (`agent tunnel response`, `agent mtls response`,
`agent credential verified`, `writer lease acquired`, `refusing loopback`).
They require `log_level: debug`; the `info`/`warn` connection, rejection,
renewal and relay lines are always present. Do not leave debug on permanently:
the per-stream tunnel lines can be voluminous.

### 4.1 Signals and fields

| Signal | Where | Fields / values | Healthy | Failure meaning |
|---|---|---|---|---|
| Tunnel connected | Panel info `agent tunnel connected` | `node`, `remote` | One line per (re)connect | — |
| Tunnel replaced | Panel info `agent tunnel replaced` | `node` | Old socket replaced by a reconnect | The node reconnected; the old stream is cancelled |
| Tunnel disconnected | Panel info `agent tunnel disconnected` | `node` | Followed by `connected` on restart | Tunnel is down; calls are 503 for a tunnel-required node |
| Tunnel rejected | Panel warn `agent tunnel rejected` | `remote`, `err` (`bearer is not a node credential`) | Absent | Wrong/global/revoked credential; no upgrade |
| Tunnel protocol fault | Panel debug `agent tunnel read ended` / `write failed` / `ping failed` | `node`, `err` | Absent | Socket/frame/protocol fault; node may remain online on the control link |
| Tunnel call | Panel debug `agent tunnel response` / `agent tunnel stream opened` | `node`, `status` | Status 200/4xx as expected | 5xx/timeout through the tunnel |
| Tunnel required but down | Panel debug `agent tunnel required but not live; refusing loopback` | `node` | Only during an intentional outage | The node is tunnel-required; loopback was refused (correct) |
| Agent API unavailable | HTTP response | `503`, code `agent_api_unavailable` | Absent | Transport/credential/cert failure; inspect the transport log |
| Tunnel stream limit | HTTP response | `503`/stream error; `tunnel stream limit reached` | Absent | More than 16 concurrent streams on one connection, or a large-stream policy violation |
| Lease state | `GET /api/nodes` | `writer_lease.holder_panel_id`, `epoch`, `expires_at`, `expired` | One live holder, expiry in the future | Foreign/stale holder; wait/force |
| Lease acquired | Panel debug `writer lease acquired` | `node`, `epoch` | On first write | — |
| Lease renewal failed | Panel warn `writer lease renewal failed; writes to the node stop` | `node`, `epoch`, `err` | Absent | This panel lost the lease; writes now fail |
| Lease expired without renewal | Panel warn `writer lease expired without renewal` | `node`, `epoch` | Absent | The renew loop missed; writes reacquire |
| Lease released | Panel info `writer lease released` | `node`, `epoch` | On graceful stop | — |
| Lease conflict | HTTP `423` | `code=node_write_lease_conflict`, `holder_panel_id`, `epoch`, `expires_at` | Absent | Another panel holds a live lease |
| Lease unavailable | HTTP `503` | `code=node_write_lease_unavailable` | Absent | Lease store failure; not a conflict |
| Relay upstream failed | Panel warn `relay-panel: upstream failed` | `node`, `host`, `path`, `err` | Absent | B unreachable/misconfigured; HTTP `502 relay_panel_unreachable` |
| Relay entry unavailable | HTTP `404` | `relay_panel_unavailable` | Absent | Row is direct, has no `public_url`, or URL invalid |
| Relay invalid target | HTTP `422` | `invalid_public_url` | Absent | `public_url` is not an absolute http(s) URL or carries credentials/query/fragment |
| Relay path retired | HTTP `404` | `relay_path_proxy_removed` | Expected if an old bookmark is used | The old `/relay/{id}` path no longer proxies |
| mTLS request failed | Panel debug `agent mtls request failed` | `addr`, `request_id`, `err` | Absent | DNS/TCP/TLS/certificate failure |
| mTLS response | Panel debug `agent mtls response` | `addr`, `request_id`, `status` | Status 200/4xx as expected | 5xx from the agent |
| mTLS stream | Panel debug `agent mtls stream opened` / `stream failed` | `addr`, `request_id`, `status`/`err` | Absent unless streaming | Streaming call failed |
| mTLS too large | Panel warn `agent mtls response too large` | `addr`, `request_id`, `limit` | Absent | Response over the buffered limit; use a streaming endpoint |
| TLS handshake failure (agent) | Agent stderr | `http: TLS handshake error from <ip>: ...` (`certificate required`, `unknown ca`, etc.) | Absent | Client cert/CA/SAN/expiry problem |
| Agent offline | `GET /api/nodes` | `presence=offline`, `last_seen`, `last_seen_sec` | `online` | No frames for > 30 s; socket swept after 240 s |
| Agent credential | Panel debug `agent credential verified` | `node`, `epoch`, `status` | `status=current` | Stale/revoked credential |
| Agent rejected | Panel warn `agent rejected` | `node`/`remote`, `err` | Absent | Bad handshake/token/protocol |
| Credential state | `GET /api/nodes` | `credential_prefix`, `credential_epoch`, `enrolled_at`, `revoked_at` | Prefix `nct_`, epoch ≥ 1 | Wrong panel's credential or revoked node |

### 4.2 Audit events

Audit lines are `msg=audit` with `audit_event=<event>` (not `event=`) plus
`actor`, `module`, `request_id`, `path`, `sha256`, `approval_id` where set.
Secret-looking `Extra` keys are redacted (`***`) before writing.

| Event | Extra fields | When |
|---|---|---|
| `node.enrollment.created` | `enrollment_id`, `node_id`, `expires_at`, `ttl_seconds` | Enrollment token minted |
| `node.credential.rotated` | `node_id`, `epoch`, `prefix` | `POST /api/nodes/{id}/rotate` |
| `node.revoked` | `node_id` | `POST /api/nodes/{id}/revoke` |
| `node.retired` | `node_id` | Node retire |
| `node.entry_mode` | `node_id`, `mode`, `public_url`, `relay_host` | `PUT /entry-mode` |
| `node.control_anchor` | `node_id`, `panel_id`, `previous_control_panel_id`, `lease_released`, `restart_required` | `PUT /control-anchor` |
| `node.api_transport` | `node_id`, `previous_transport`, `transport`, `restart_required` | `PUT /api-transport` |
| `node.writer_lease_force` | `node_id`, `holder_panel_id`, `epoch`, `previous_holder`, `previous_epoch`, `had_previous_row` | Forced takeover |

The audit trail records the fact, never the secret. A token in `Extra` would be
redacted, but call sites also never put one there.

### 4.3 Log sources

```bash
journalctl -u saopanel -o cat --since '30 min ago'
journalctl -u saopanel-agent -o cat --since '30 min ago'
# Audit only:
journalctl -u saopanel -o cat | grep 'audit_event='
# One node across both:
journalctl -u saopanel -o cat | grep -E 'node=node-b|node-b'
```

Container shape: `docker logs <panel>` / `docker logs <node>`; the same lines.

### 4.4 Alerts to build (no built-in metrics)

- A node with `api_transport=tunnel` is `presence=offline` for > 5 min.
- More than N `agent tunnel disconnected` / `tunnel down` lines in 10 min.
- Any `agent mtls request failed` or TLS handshake error repeating.
- A 423 rate above baseline for a node (lease contention or a dead holder).
- Any `relay-panel: upstream failed` / `502 relay_panel_unreachable`.
- Disk > 80% on a node before a large transfer.
- A `503` rate spike concentrated on one node (transport/cert, not global).

## 5. Security checklist

### 5.1 Wire and credentials

- **No plaintext cross-host.** Remote agents use `server: wss://...`; mTLS uses
  `https://`; port 80 is closed on the panel and nodes. `ws://` is only for
  same-host development. The code does not enforce this; the deployment check
  is mandatory.

  **Relay-Panel caveat:** `public_url` may be `http://` (the code allows an
  internal target). The master→B hop is then plaintext even though users reach
  the master over HTTPS. If your baseline forbids any plaintext cross-host,
  use `https://` for `public_url` (B must present a certificate) or keep both
  panels on a segment you explicitly treat as trusted. Do not claim the relay
  is end-to-end encrypted when `public_url` is `http://`.
- **Token not in URL, logs, argv or env.** `/agent` and `/agent/tunnel` take
  the credential in `Authorization: Bearer` only; there is no query parameter.
  Enrollment/rotation tokens are shown once and stored in `0600` files.
  `nct_`/`enr_` plaintext must not appear in `ps`, shell history, proxy logs or
  the agent/panel logs; only display prefixes and SHA-256 hashes are allowed.
- **Per-panel `nct_`.** Never copy an `nct_` between panels or hosts. Never put
  the panel's global `state/node.token` on a remote node. The home node may use
  the global token; `/agent/tunnel` refuses it (401).
- **Approval tokens.** `X-Approval-Token` is passed through the tunnel/relay
  unchanged; the agent re-verifies NodeID/tool/body hash. Do not log the token
  or its body; audit stores `approval_id`/`approval_jti`, not the secret.
- **NodeID binding.** The tunnel's node identity is the credential's node; there
  is no NodeID query parameter or Hello on `/agent/tunnel`. Do not add a
  client-supplied NodeID header or path. The panel's BFF target must stay the
  node row, not the request.

### 5.2 Cookies, CSRF and the B panel trust boundary

- Relay Host requests bypass the master's entrance, IP allowlist, CSRF,
  security headers and admin session gate **by design**. B's own login/2FA/
  RBAC and CSRF are the protection there. Do not assume the master protects B.
- Both panels must use host-only cookies. Do not set `Domain=.example.com`;
  two panels under one parent domain would share/overwrite session and CSRF
  cookies. Verify `Set-Cookie` has no `Domain=` attribute for relay/direct.
- B must treat the relay Host as its canonical public origin. Otherwise B's
  absolute links and CSRF origin checks point at its internal target.
- Direct: B is a separate trust domain. Do not share the master's panel signing
  key, admin password, 2FA seed or session secret with B.
- A read-only panel uses `SAOPANEL_READ_ONLY=1` and a `pc_` client identity
  (`SAOPANEL_READ_ONLY_CLIENT_ID` optional). It must not hold the master's
  write credential or approval key. Do not give B a write credential "for
  convenience" while it is supposed to be read-only.

### 5.3 Relay Host is not an open proxy

- Only Hosts configured as a node's `relay_host` are proxied. An unknown Host
  falls through to the master's normal routing; it is never forwarded to an
  arbitrary target.
- The upstream target always comes from the node row (`public_url`), never from
  the request or a header. The code re-validates the URL at request time.
- `relay_host` is globally unique per panel DB; a duplicate is `409`. It must
  be a DNS name, not an IP or wildcard `*`.
- If a front proxy sits in front of the master, it must preserve the original
  `Host`; rewriting it to the master's name disables relay matching.
- Restrict the master's egress to B's `public_url` host/port where possible.
  The relay is a proxy, not a general internet gateway.
- Do not expose a relay Host for a backend that is not B, and do not point
  `public_url` at the master itself (loop).

### 5.4 mTLS

- `ClientAuth=RequireAndVerifyClientCert`, TLS ≥ 1.2, no
  `InsecureSkipVerify`, server certificate verified against
  `nodes.mtls.ca_file`.
- The client CA is scoped: it should sign panel client certificates only, not
  arbitrary user/device certificates.
- The server certificate SAN must match the dialed name/IP; do not disable
  hostname verification.
- mTLS is machine identity, not authorization: the bearer token and approval
  headers still apply on every `/v1` call.
- No plaintext fallback. If the certificate is missing/expired, the call is
  `503`; do not "temporarily" move the row to loopback on a remote node.
- Certificate/key files `0600`; issuance and revocation are deployment
  processes. Replacing the mTLS files takes effect without a restart (next
  handshake/call, or `systemctl reload`); the `panel_tls` listener still needs
  a panel restart. See §1.3.

### 5.5 Checklist

| # | Requirement | Verification |
|---|---|---|
| 1 | Remote `server:` is `wss://`; port 80 closed | `grep '^server:'`; firewall/`curl http://` fails |
| 2 | No `nct_`/`enr_` in URL/log/argv/env | log scan, `ps`, proxy logs; only prefixes/hashes |
| 3 | Global node token only on the panel/home agent | remote nodes have their own `nct_`; `/agent/tunnel` rejects the global token |
| 4 | Approval header passed through, never logged | agent audit has approval_id/jti, not the token |
| 5 | Cookies host-only; B uses relay Host as origin | `Set-Cookie` has no `Domain=`; B links use relay Host |
| 6 | B is a separate trust domain | separate admin/2FA/keys/DB; read-only client uses `SAOPANEL_READ_ONLY=1` |
| 7 | Relay Host is not an open proxy | only configured Hosts proxied; target from node row; unique |
| 8 | mTLS enforces client cert and hostname | negative TLS checks in §2.3.2 pass |
| 9 | Firewall default-deny; mTLS inbound scoped | `nft`/`ufw` review; no public 7443 |
| 10 | Secrets at rest | `panel.yaml`/`agent.yaml`/tokens/keys `0600`; dirs `0700`; backups `0600` |
| 11 | Audit trail covers identity/entry/anchor/force | `audit_event=` events in §4.2 present |
| 12 | No plaintext relay hop (or explicit risk acceptance) | `public_url` scheme is `https` unless documented exception |

## 6. Capacity, backpressure and disk

### 6.1 Transport envelope

Constants in this build (`internal/tunnel/frame.go`,
`internal/core/nodehub/tunnel.go`, `internal/agentcore/tunnel_client.go`):

| Limit | Value | Where |
|---|---|---|
| Max frame payload | 1 MiB (`MaxFramePayload = 1 << 20`) | Protocol; every frame |
| Body chunk | 64 KiB (`tunnelBodyChunk = 64 << 10`) | Panel/agent stream copies |
| Max bytes per stream | 8 GiB (`8 << 30`), each direction | Panel and agent defaults |
| Max concurrent streams per connection | 16 (`defaultTunnelMaxStreams`) | Panel hub |
| Operational large-stream budget | **2** concurrent large transfers | Runbook policy, not a config key |
| Stream idle timeout | 2 min | Panel/agent |
| Total stream timeout | 4 h | Panel |
| Connection idle | 5 min | Panel |
| Ping interval | 30 s | Panel |
| Frame queue | 64 frames per connection | Panel writer |
| Dial timeout | 5 s | Agent tunnel client |
| Write timeout | 10 s | Panel tunnel writer |

Important: **there is no `nodes.tunnel.*` YAML block in this build.** The plan's
`max_stream_bytes`/`frame_bytes`/`large_stream_concurrent` keys are not parsed;
unknown keys fail startup. Changing the 8 GiB/1 MiB values requires a code
change and rebuild. `2 large streams` is an operational budget: the code
accepts up to 16 concurrent streams with no size class, and a third large
transfer will be admitted and compete for the same uplink. Enforce the budget
by scheduling one or two large jobs per node, not by configuration.

The 8 GiB cap is per stream, not per frame. The panel/agent hold only the
current chunk(s), not the whole file. Worst-case queued body per connection is
roughly `64 frames × 64 KiB ≈ 4 MiB` (plus headers), because body chunks are
64 KiB even though the protocol permits 1 MiB frames.

### 6.2 Endpoint limits (transport ≠ endpoint)

The tunnel can carry 8 GiB, but the **agent API endpoints** still impose their
own limits:

- `PUT /v1/files/content`: 4 MiB buffered body (`maxFileWriteBytes`).
- `POST /v1/files/upload`: 64 MiB buffered body (`fileUploadMaxBytes`); the
  comment in `internal/agentcore/api_files_upload.go` explicitly says the
  streaming multi-GB upload is not implemented.
- Downloads (`GET /v1/files/download`, site backup downloads) stream from disk
  and can use the tunnel envelope; they are the proven large-transfer path.
- A multi-GB **upload/restore through `/v1/files/upload` will fail with 413**
  even though the tunnel itself would accept it. **Gap:** do not plan GB-scale
  uploads through this endpoint until a streaming upload handler exists.

This distinction matters for backups: downloading a site backup is fine;
uploading/restoring a multi-GB archive through the panel's file upload is not.

### 6.3 Backpressure

- The panel reads the agent response in 64 KiB chunks and writes frames. A slow
  browser/network fills the frame queue, which blocks the stream copy, which
  blocks the agent's HTTP response body read, which slows the agent handler.
  There is no unbounded buffering.
- Uploads propagate backpressure the other way: browser body → panel frames →
  agent loopback request → agent write pipeline; a slow agent disk slows the
  browser upload. Do not set a huge client timeout and assume the panel will
  buffer it.
- Idle (2 min) and total (4 h) timeouts abort a stuck stream. A cancelled
  browser request sends `CANCEL`; the agent cancels its loopback request.
- A declared body over the stream cap fails that stream. A frame over the
  1 MiB protocol limit is a protocol violation: the panel closes that tunnel
  connection, so all streams on it fail; the node stays online on the control
  link and reconnects. The frame error does not take the node's row offline by
  itself.
- Per-connection stream limit (16) returns a busy/unavailable error for the
  17th stream; it does not close the connection.

### 6.4 Disk

- Panel: the tunnel does not spool files to disk. DB/WAL, audit and debug logs
  grow; under heavy streaming the `agent tunnel response` debug lines can add
  up. Enable log rotation and avoid debug level permanently in production.
- Agent: downloads read existing files; uploads are buffered in memory up to
  64 MiB and then written through the safety pipeline. The pipeline's
  before-image snapshot is capped at 4 MiB (`snapshot.FullMax`); larger
  overwrites are **not** fully recoverable through the panel snapshot. Plan
  external backups for large files.
- Site backup/restore and app data can need several times the artifact size
  (archive + extracted tree + old tree/trash). Check `df -h /opt/saopanel` and
  the data mount before restore; free space or reschedule at > 80% used.
- Disk full must fail closed (write error), not truncate silently. Verify the
  error path on the canary by testing a small write after filling a scratch
  filesystem, not the production data disk.
- Orphaned temp/trash files are an operator cleanup item; there is no global
  "24 h temp cleanup" guarantee in this build.

### 6.5 Relay-Panel

- Relay-Panel is for small requests/UI. Large files and site backups must use
  the direct link, per the plan's frozen rule. The reverse proxy streams
  (`FlushInterval=-1`) but the master's uplink becomes the bottleneck and there
  is no relay-specific size policy in code.
- If a user needs a GB download from B, give them a direct URL to B rather than
  a relay Host URL.

### 6.6 Sizing examples

- 1C1G panel + 2 concurrent 8 GiB downloads: memory stays in the low tens of
  MiB (chunk/queue bound), CPU is network-bound; the 4 h total timeout is the
  practical ceiling on a slow uplink.
- 8 GiB at 100 Mbit/s ≈ 11 min; at 1 Gbit/s ≈ 1 min. Two large streams share
  the same uplink; do not plan 2× line rate.
- A 64 MiB upload is the endpoint ceiling; it fits in memory but is still a
  single buffered request. Do not run several in parallel on a 1C1G node.
- Relay-Panel small requests: size by request rate and master uplink, not by
  file size.

## 7. Deployment inputs still required

These are not code changes; they block production rollout until supplied.

| # | Input | Why it is needed | Blocks |
|---|---|---|---|
| 1 | A unique `panel.id` for every panel | Lease holder/audit identity; hostname is unstable in containers | Any multi-panel write/force |
| 2 | DNS A/AAAA/CNAME for the master and every `relay_host` | Relay matching and browser TLS | Relay-Panel |
| 3 | TLS certificate(s) covering the master and every `relay_host` (per-host or a correctly scoped wildcard) | Browser rejects an uncovered Host | Relay-Panel |
| 4 | B panel public URL + TLS (direct and/or relay target) | Users open B; relay proxies to it | Direct / Relay-Panel |
| 5 | Agent server certificates with SAN = `advertise` name/IP, signed by the panel's `nodes.mtls.ca_file` | mTLS hostname verification | mTLS |
| 6 | Panel client certificate/key signed by each agent's `client_ca_file` | Agent requires a client cert | mTLS |
| 7 | Per-panel enrollment capability: each panel that anchors a node must enroll it and hold its own `nct_` | An `nct_` is not portable between panels | Direct/anchor move |
| 8 | Firewall rules: node outbound WSS 443; inbound mTLS 7443 only from panel IPs; master/B 443; master→B target port | Reachability and attack surface | Tunnel/mTLS/Relay/Direct |
| 9 | Certificate lifecycle owner (issuance, revocation, CRL/OCSP; no ACME) | Panel/agent never issue or revoke; mTLS files reload without a restart, `panel_tls` needs one; expiry is a 503 | mTLS/Relay/Direct |
| 10 | B panel admin/2FA and host-only cookie configuration; canonical relay Host origin | B is its own trust domain; cookies/CSRF/links | Relay-Panel/Direct |
| 11 | Read-only panel identity (`SAOPANEL_READ_ONLY=1`, client id/key) if B only reads | Avoid giving B write credentials | Multi-panel read-only |
| 12 | Decision on a shared lease store, or acceptance that the lease is per database | `node_writer_leases` is in the panel SQLite DB; separate DBs do not coordinate | Cross-panel writes |
| 13 | Shared panel DB/auth key for direct-overview reads, or explicit acceptance of `503 secondary_panel_auth_failed` | `GET /api/nodes/{id}/overview` reads B with A's admin session through B's own `/api/nodes`; it cannot work without shared users/sessions | Master overview of direct nodes (shared DB only; the read-only route exists) |
| 14 | Backup destination and restore drill | DB rows/credentials/leases are the rollback state | Every layer |
| 15 | Monitoring/log retention and alert routing | No built-in P8 metrics; logs are the signal | Operations |
| 16 | Capacity/uplink plan (2 large streams, disk headroom) | 8 GiB streams share uplink; upload endpoint caps at 64 MiB | Large transfers |

Two items deserve explicit sign-off before production:

1. **Cross-panel lease scope.** Separate panel databases do not share
   `node_writer_leases`. The current supported shape is one control anchor plus
   read-only panels. If the product requires two panels to write one node, a
   shared lease store must be designed; the current table is not it.
2. **Direct-overview scope.** A direct-mode node is offline in the master's own
   roster because the master has no credential for B's agent. The read-only
   `GET /api/nodes/{id}/overview` route now reads B's `/api/nodes` with A's
   admin session and returns B's `{node,health,counts}` (the 26-check
   `overview-live` E2E plus the five checks in the `shared-db` slice;
   `docs/evidence/P8-6-direct-overview-e2e.md`, `P8-acceptance.md` §4.10–4.11).
   It works only on a shared panel DB/auth key; separate DBs fail closed with
   `503 secondary_panel_auth_failed`, redirects with
   `502 secondary_panel_redirected`, and timeouts with
   `504 secondary_panel_timeout`. Do not promise master dashboards for direct
   nodes on separate-DB deployments.

## 8. Verification

Run from the checkout root:

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go
export GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache
export GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod
export GOPROXY=https://goproxy.cn,direct

# 1. The static rollout validator (read-only; no Docker, no network, no node changes).
bash -n scripts/accept-p8-rollout.sh
bash scripts/accept-p8-rollout.sh

# 2. Code and architecture gates.
go test ./... -count=1
go run ./internal/tools/lintarch

# 3. Optional runtime E2E (Docker; test containers only, never production nodes).
bash scripts/accept-p8-tunnel.sh
bash scripts/accept-p8-mtls.sh
```

Expected: `accept-p8-rollout.sh` prints `P8 ROLLOUT PASS` and exits 0;
`go test ./...` is all-pass; `lint-arch: 0 violation(s)`. The two Docker
scripts are separate evidence paths and are not invoked by the static
validator.

Manual two-host matrix (after the static checks):

| # | Scenario | Expected |
|---|---|---|
| 1 | Node A (home) on loopback; node B tunnel; node C mTLS | Each row has the expected `api_transport`; no cross-talk |
| 2 | Relay-Agent: users only on master | B has no user entry; master reads/writes via tunnel |
| 3 | Relay-Panel: master proxies B's UI on a relay Host | B login/cookies/CSRF work; `/relay/{id}` is 404 |
| 4 | Direct: users open B | B login works; B writes only if it is the anchor; A's `GET /api/nodes/{id}/overview` returns B's verdict (shared DB only, else `503`) |
| 5 | A→B anchor move + agent restart | Only B is connected; A's row offline; audit has `lease_released` |
| 6 | B→A anchor revert | Only A is connected; B's row offline |
| 7 | Lease conflict (shared store shape) | 423 with holder/epoch; force moves it and bumps epoch |
| 8 | Tunnel down / agent down / panel down | 503, reconnect on start, no loopback fallback for remote nodes |
| 9 | mTLS negative tests | No API body without a trusted client cert; no plaintext |
| 10 | Large download + SSE through tunnel | Streaming works; node stays online; no whole-file buffering |
| 11 | Log/argv/URL scan | No `nct_`/`enr_` plaintext, no approval token |
| 12 | Rollback drills on the canary | mTLS→tunnel, relay→direct, anchor revert, lease release all verified |
