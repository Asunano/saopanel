# P8-6 certificate reload E2E: panel + agent mTLS rotation without a restart

Status: passed. This is the real-process slice that the P8-5 unit tests could
not cover: a `saopanel` process and a `saopanel-agent` process, joined by the
direct mTLS data plane, rotate the agent server certificate, the agent client
CA and the panel client certificate on disk, then reload them with SIGHUP (and
the panel's next-call mtime path) **without restarting either process**.

```text
acceptance:  scripts/accept-p8-cert-reload.sh
checkout:    9d4a759 (+ uncommitted P8 work, not committed)
toolchain:   go1.23.12 linux/amd64 from .toolchain
run:         umask 0022; bash scripts/accept-p8-cert-reload.sh -> exit 0
docker:      not used; both processes are host processes in this PID namespace
final pids:  panel 258 (boot 2 after the one-time row switch), agent 164 (boot 1)
final node:  p8r-cert-reload-node
```

## 1. Shape

The two processes share one installation root, exactly like the co-located
panel + built-in agent shape in the dev image. That is what makes the agent API
token and the panel approval key naturally available to both; no credential is
copied between roots for the data plane.

```text
host PID namespace, <tmp>/root
  |
  +-- [ saopanel ] host process, 127.0.0.1:18130
  |     panel DB + auth + approval key
  |     client identity: state/secrets/node-mtls/{panel.crt,panel.key,ca.crt}
  |     SIGHUP -> bff.Client.ReloadMTLS
  |
  +-- [ saopanel-agent ] host process, 127.0.0.1:17443
        server identity: etc/agent/pki/{server.crt,server.key}
        client CA:       etc/agent/pki/client-ca.crt
        transport=mtls, no tunnel client
        SIGHUP -> APIServer.ReloadTLS
  |
  +-- panel BFF --https + client cert--> agent API --+--> /v1/files
                                                      +--> /v1/files/content
```

The panel starts first, enrolls the agent with a one-shot `enr_` token, and the
agent connects its control link. P8-5 still has no admin HTTP setter for
`nodes.api_transport`, so the script stops the panel once, writes the row
through the product's own `nodehub.Registry.SetAPITransport`, and restarts the
panel. **That is the only restart in the run.** The reload baseline (PID and
`/proc/<pid>/stat` starttime) is recorded after this setup restart, and all
certificate rotation/negative/repair phases below keep the same two PIDs.

The agent's `agent.yaml` sets `agent.api.transport: mtls`, a server
certificate, a client CA and an advertised `https://127.0.0.1:17443` origin.
The panel's `panel.yaml` sets `nodes.mtls` to the panel client identity. The
agent starts no tunnel client (`agent.api.transport=mtls`), so every tested
read crosses the mTLS listener.

## 2. Checks and evidence

Every row is a `PASS` line from the final run. The run has 44 PASS lines and
ends with:

```text
P8-6 certificate reload E2E PASSED (panel_boots=2, node=p8r-cert-reload-node, panel_pid=258, agent_pid=164)
```

### 2.1 Shape, enrollment and CA-A baseline

| # | Check | Evidence |
|---|-------|----------|
| 1 | Binaries built from the current checkout; no Docker | `built saopanel and saopanel-agent from the current checkout`; `ports panel=18130 agent=17443; no Docker` |
| 2 | Two independent CA chains and two server/client identities generated | `CA-A, CA-B, two server certs (SAN 127.0.0.1/localhost) and two panel client certs generated`; `A and B chains verify independently; panel client A does not chain to CA B` |
| 3 | Panel and agent are host processes in this PID namespace, with the expected binaries | `panel pid 127 (boot 1) and agent pid 164 are host processes in this PID namespace`; cmdline checked as `.../bin/saopanel` and `.../bin/saopanel-agent` |
| 4 | Agent listens with mTLS and advertises the https origin | `agent HTTP API listening addr=127.0.0.1:17443 transport=mtls url=https://127.0.0.1:17443` |
| 5 | Agent starts no tunnel client | `agent tunnel disabled reason="agent.api.transport=mtls"` |
| 6 | Agent API token exists, is a regular file, content never printed | `agent API token is a regular file with mode 640 (content withheld)` |
| 7 | Enrollment succeeds; node is online before the row switch | `POST /api/nodes/enroll -> 201 … node=p8r-cert-reload-node token=enr_… (plaintext withheld)`; `node … online with api_transport=loopback and a Hello API address (has_agent_api=true)` |
| 8 | One-time row switch to `api_transport=mtls` | `node … row now has api_transport=mtls and api_addr=https://127.0.0.1:17443 (panel stopped)` |
| 9 | Restarted panel reads the row and configures its mTLS client | `panel boot 2 reads api_transport=mtls; node mTLS client configured` |
| 10 | Panel list + content read over CA-A mTLS | `panel read and content over mTLS with CA-A: HTTP 200, marker matches` |
| 11 | Plaintext HTTP is not served | `plaintext HTTP is refused with 400 and no API body` |
| 12 | A client without a certificate fails client auth | `tlsv13 alert certificate required` |
| 13 | Panel client A completes TLS; bearer gate stays separate | `agent serves CA-A server cert sha256=20:F4:2D:29:9B:C…; panel client A reaches the bearer gate (401 unauthenticated)` |
| 14 | Server identity is verified, not skipped | `CA-A mTLS is real: server identity verified, client certificate required, bearer gate separate` |

### 2.2 Agent rotation to CA-B, SIGHUP, old identity rejected

| # | Check | Evidence |
|---|-------|----------|
| 15 | Reload baseline recorded | `baseline pids: panel=258 agent=164 (starttime recorded)` |
| 16 | Agent SIGHUP reloads CA-B server cert and client CA in place | `agent SIGHUP reloaded CA-B server cert/client CA in place (no restart)` |
| 17 | Agent now serves the new server certificate | `agent now serves CA-B server cert sha256=34:22:6C:EE:D9:6…` (openssl s_client fingerprint equals `server-b.crt`) |
| 18 | Old CA-A client certificate is rejected at the handshake | `tlsv1 alert unknown ca`; curl exit 56, HTTP code 000 |
| 19 | New CA-B client certificate completes TLS | `new CA-B client certificate completes TLS and reaches the bearer gate (401)` |
| 20 | Running panel's old CA-A identity fails closed | `the running panel's old CA-A client identity fails closed (503 agent_api_unavailable) without a restart` |
| 21 | Panel's new CA-B identity reaches the agent | `panel files replaced with CA-B; the next call reloaded on mtime and answered 200 (no SIGHUP, no restart)` |

The old-identity check needs one detail. The panel's successful CA-A reads in
section 2.1 left an idle keep-alive TLS connection. An established TLS
connection is not re-handshaked, so the first call after the agent rotates may
still use the old connection and succeed. The script therefore sends SIGHUP to
the panel **while its files are still CA-A**: this reloads the same identity and
closes the idle connections, forcing the next call through a fresh handshake.
That fresh handshake is rejected by the agent's new CA-B client CA and the
panel answers `503 agent_api_unavailable`. The direct `curl` with the CA-A
client certificate and the CA-B server CA separately proves the same rejection
on a brand-new connection (`tlsv1 alert unknown ca`). This is a property of
TLS connection reuse, not a test workaround; it is listed in the gaps.

### 2.3 Bad replacements: keep previous identity vs fail closed

| # | Check | Evidence |
|---|-------|----------|
| 22 | Mismatched **agent** cert/key rejected on SIGHUP, process survives | `agent rejected the mismatched cert/key on SIGHUP and kept the previous CA-B identity` |
| 23 | Agent log names the failure and the retention policy | `msg="agent API TLS reload failed; previous certificate remains active"`; `tls: private key does not match public key` |
| 24 | Previous identity still serves new handshakes and panel calls | `new handshakes and the panel still use the previous CA-B identity (200)` |
| 25 | Bad agent state never becomes plaintext | `the bad reload left the listener TLS-only (plaintext still 400, no API body)` |
| 26 | Repair + SIGHUP recovers without a restart | `agent files repaired; SIGHUP reloaded CA-B again and the panel read answered 200` |
| 27 | Mismatched **panel** cert/key rejected on SIGHUP, process survives | `panel rejected the mismatched cert/key on SIGHUP and stayed up` |
| 28 | Panel log names the fail-closed policy | `msg="panel mTLS client reload failed; mTLS calls fail closed until the files parse"` |
| 29 | Panel call fails closed with 503, zero agent requests | `panel fails closed while the files are mismatched: 503 agent_api_unavailable, zero agent requests` |
| 30 | Panel HTTP rescue surface stays healthy | `panel HTTP surface stays healthy (/healthz 200); only the mTLS call failed` |
| 31 | Repair + SIGHUP recovers | `panel files repaired; SIGHUP reloaded CA-B and the panel read answered 200` |

The two policies are deliberately different and both are observed on the wire:

- **Agent server**: a failed reload keeps the previous certificate and client
  CA. New handshakes still use CA-B, the panel keeps reading, and a plaintext
  request still gets 400 from the TLS listener. The listener is never taken
  down by a bad file.
- **Panel client**: a failed reload leaves the previous client object in memory
  but every mTLS call fails closed before it uses that object. The panel
  answers `503 agent_api_unavailable`, the agent's request count does not move,
  and `/healthz` stays 200. This is the documented `ReloadMTLS` contract: a
  broken replacement never silently keeps authenticating with the old
  certificate.

### 2.4 Final identity, no restart, secret hygiene, cleanup

| # | Check | Evidence |
|---|-------|----------|
| 32 | Final served cert is CA-B, CA-B panel client works, CA-A client rejected | `final state: CA-B server cert served, CA-B panel identity works, CA-A client rejected` |
| 33 | No restart across rotation/negative/repair | `no restart across rotation/negative/repair: panel pid 258 and agent pid 164 unchanged` |
| 34 | Same `/proc` starttime, stronger than PID equality | `panel /proc starttime 22710097 and agent /proc starttime 22710019 unchanged` |
| 35 | No panel-side agent call used plaintext; no tunnel | `no panel-side agent call used plaintext http and no tunnel data plane was opened` |
| 36 | No private key, API token, node token or Bearer header in either log | `no private key, agent API token, node token or Bearer header in any process log` |
| 37 | Private keys remain mode 0600 | `private key files remain mode 0600 (agent server key, panel client key)` |
| 38 | Cleanup stops both groups and removes the temp tree | `both process groups stopped; panel and agent ports are free; temp tree removed` |

The secret scan is content-based and count-only in its failure path: it strips
the PEM armor from every generated private key and searches the saved panel and
agent logs for the first 40 body characters, and it searches for the full agent
API token and node token without printing either value. It also rejects a
literal `PRIVATE KEY` marker or `Authorization: Bearer` line. No match is the
PASS condition.

## 3. What the negative cases actually prove

- **The agent's server identity really changed.** `openssl s_client` opens a
  fresh connection with the CA-B client cert, verifies the server against
  CA-B, and its leaf fingerprint equals `server-b.crt`. The fingerprint is not
  inferred from a log line.
- **The old client identity really stopped working.** Direct `curl` with the
  CA-A client cert gets a TLS alert (`unknown ca`), not an HTTP status. The
  panel's still-CA-A process gets a fresh handshake (after its SIGHUP closes
  idle connections) and answers 503. Both are observed without restarting the
  agent or the panel.
- **The new client identity really works.** Direct CA-B `curl` reaches the
  bearer gate (401, because no bearer token was sent), and the panel's CA-B
  identity gets HTTP 200 with the node-only marker.
- **Bad files do not crash or downgrade.** The agent logs the failed reload and
  keeps serving CA-B; the panel logs the failed reload and answers 503 without
  reaching the agent. A plaintext request still gets the TLS listener's 400
  response in both bad states, never an API body.
- **No restart is hiding the result.** PID equality alone could miss a
  same-PID `exec`; the script records `/proc/<pid>/stat` field 22 (starttime)
  and rechecks it after every SIGHUP. Both values are unchanged from the
  post-setup baseline through the final repair.

## 4. Gates

Run with the pinned toolchain and the documented `umask 0022`:

```text
umask 0022
go test ./... -count=1                     exit 0; 78 packages ok, 10 with no test files
go run ./internal/tools/lintarch            lint-arch: 0 violation(s)
bash -n scripts/accept-p8-cert-reload.sh    exit 0
bash scripts/accept-p8-cert-reload.sh       exit 0; 44 PASS lines, footer above
```

One environment note, recorded rather than hidden: the first `go test ./...`
in this session ran under the harness's default `umask 0077` and failed
`internal/paneltls.TestBadPrivateKeyPermissionsRejected`. The test writes a key
with `os.WriteFile(..., 0o644)` and expects the process to reject a
world-readable key; with umask 0077 the file is created mode 0600, so no
rejection happens. Re-running under `umask 0022` passes. That is a
test-fixture sensitivity to the caller's umask, not a certificate-reload
regression, and it is listed in the gaps.

The acceptance script itself sets `umask 022` after creating its temp root, so
the generated key modes are deterministic regardless of the caller's umask.

## 5. Cleanup

By default the script stops the agent and panel process groups, checks that
both ports no longer listen, and removes `build/p8r-cert-reload.<pid>` (the
gitignored temp tree). The final run printed:

```text
PASS both process groups stopped; panel and agent ports are free; temp tree removed
```

`KEEP=1 bash scripts/accept-p8-cert-reload.sh` keeps the root, logs, and PIDs
for inspection. The script never invokes Docker and requires no daemon: it uses
`curl`, `jq`, `openssl`, `timeout`, `ss`, `sha256sum`, and the checkout's Go
toolchain.

## 6. Remaining certificate lifecycle gaps

This run proves rotation and reload correctness for one panel, one agent and
one host. It does **not** implement or exercise the rest of a certificate
lifecycle:

1. **Operator-driven rotation only.** There is no automatic renewal, ACME
   renewal hook, expiry watcher, or scheduler that sends SIGHUP. An operator
   replaces files and signals the process (or relies on the next mTLS call).
2. **No systemd reload contract.** `ExecReload`, `KillSignal=HUP`, unit
   sandboxing, journald and service-manager restart policy are not exercised;
   both processes are started directly and their stdout/stderr goes to files.
3. **One panel client identity for every mTLS node.** The panel presents the
   same `nodes.mtls` certificate to every agent; there is no per-node client
   identity, per-node CA, or panel identity selection.
4. **No revocation.** Removing the old CA from `client_ca_file` is the only way
   to stop an old client identity. There is no CRL, OCSP, serial allowlist or
   per-credential revocation, and the agent does not map the client cert CN to
   a node or panel identity.
5. **No expiry handling.** Certificates are loaded when files change, not when
   they approach expiry. An expired server certificate is still served until a
   new file is installed and a reload happens; clients will reject it at the
   handshake. There is no expiry warning or proactive reload.
6. **Established connections outlive a rotation.** SIGHUP and the mtime check
   affect new handshakes and new connections. An idle or in-flight keep-alive
   connection keeps the old TLS session until it closes. The test makes this
   visible: it must close the panel's idle connections with a SIGHUP before the
   old client identity is forced through a fresh handshake. There is no
   connection draining or forced close-all on reload.
7. **Failed reloads are log-only.** The agent keeps the previous identity and
   the panel fails closed, but neither emits a metric, audit event, alert or
   retry counter. An operator sees the failure only in the process log.
8. **Private-key permissions are not revalidated on node mTLS reload.**
   `tlsreload` checks that each file is regular and that cert/key/CA parse as a
   unit; it does not reject a reloaded private key that became
   group/world-readable. The script verifies the installed modes at the end,
   but a bad mode would not stop the reload. The panel's separate HTTPS
   listener has its own permission check; the node mTLS path does not.
9. **mtime+size is not content identity.** A replacement that preserves both
   the size and mtime of all three files is only picked up by an explicit
   SIGHUP. There is no inotify watch, content hash, or periodic forced read.
10. **No atomic multi-file swap.** The loader reads cert/key/CA as one unit, so
    a half-written rotation fails as a whole instead of serving a mismatched
    pair. But nothing coordinates the writer: a window where one file is new
    and another is old is possible, and the two processes handle it with
    different policies (agent keeps the previous identity, panel fails closed).
    Concurrent writers and rollback of a partially applied rotation are not
    tested.
11. **No trust-bundle rollout procedure.** A CA file may contain multiple
    certificates, but the run rotates from exactly one CA to exactly one CA.
    A staged rollout (add new CA, rotate servers, then remove old CA), overlap
    windows and rollback are not covered.
12. **No key algorithm or curve rotation.** The fixtures are RSA-2048; ECDSA,
    key-size changes, CSR/issuer integration and OCSP stapling are not tested.
13. **No panel HTTPS listener rotation.** This evidence covers the panel's
    outbound node mTLS identity and the agent's mTLS API listener, not
    `panel_tls` (the separate HTTPS listener serving the panel UI).
14. **No token rotation in the same flow.** The agent API bearer token is read
    per call but is not rotated here; certificate rotation and bearer-token
    rotation are independent operations.
15. **Single-host, single-pair topology.** No second node, no multi-node
    fan-out, no network partition or reconnect during rotation, no NAT/DNS
    SAN, and no cross-host clock or filesystem differences.
16. **The `paneltls` permission test is umask-sensitive.** The test fixture
    relies on the process umask preserving `0644`; as noted in the gates, the
    suite must run with `umask 0022` for that test to observe the intended
    rejection.

## 7. Reproduce

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache GOMODCACHE=$GOPATH/pkg/mod
export GOPROXY=https://goproxy.cn,direct
umask 0022
bash scripts/accept-p8-cert-reload.sh          # stop processes, remove temp tree
KEEP=1 bash scripts/accept-p8-cert-reload.sh   # keep root, logs and pids
```

Ports and identities can be overridden: `HOST_PORT` (18130), `AGENT_PORT`
(17443), `PANEL_ID`, `NODE_ID`, `ADMIN_USER`, `ADMIN_PASS`, `KEEP`.

## 8. Files

- `scripts/accept-p8-cert-reload.sh` — new host-process acceptance: CA-A/CA-B
  PKI generation, enrollment, one-time `api_transport` row switch, CA-A
  baseline, CA-B agent/panel rotation, old-identity rejection, mismatched
  agent/panel negatives with repair, PID/starttime checks, secret scan and
  cleanup.
- `docs/evidence/P8-6-cert-reload-e2e.md` — this document.

No product source, migration, API endpoint, Dockerfile or deploy unit was
changed. No Docker command was run for the acceptance. No `git add` or
`git commit` was run.
