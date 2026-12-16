# P8-6 mTLS E2E: panel to agent over direct mutual TLS

Status: passed. This is the direct-TLS slice of P8-6: the panel reaches the
agent's HTTP API over `https` with a client certificate, the row's
`nodes.api_transport=mtls`, and the agent starts no tunnel client. Relay-Panel,
the control-anchor switch and `entry_mode` changes remain outside this slice.

```text
acceptance:  scripts/accept-p8-mtls.sh
checkout:    worktree at 9d4a759 (+ uncommitted P8 work, not committed)
base image:  saopanel:dev-review (ID 341216f0161c, never modified)
test image:  saopanel:p8m-mtls (built from this checkout, removed on exit)
docker:      29.10.1, x86_64
run:         bash scripts/accept-p8-mtls.sh   -> exit 0
```

## 1. Shape

One container runs the dev image's entrypoint: the panel process and its
built-in agent process, each owned by the image's `sh` wrapper, in the **host's
network namespace**. The host namespace is deliberate: a published port puts
the docker userland proxy in front of the listener, which rewrites a TLS
handshake failure into a bare `SSL_ERROR_SYSCALL` reset and hides which alert
the agent sent. On the host loopback the test sees the real
`certificate required` / `unknown ca` / `400 Bad Request` behaviour.

```text
host loopback
  |
  +-- 127.0.0.1:18108   panel HTTP (browser/API, entrance off)
  |
[ p8m-panel container, network=host, volume p8m-panel-root ]
  |
  +-- panel process: nodes.mtls client identity
  |     cert/key/ca in /opt/saopanel/state/secrets/p8-mtls
  |
  +-- saopanel-agent: agent.api.transport=mtls
        listen  127.0.0.1:17443
        advertise https://127.0.0.1:17443  (Hello/api_addr)
        ClientAuth=RequireAndVerifyClientCert, TLS 1.2+
        no tunnel client  -> "agent tunnel disabled reason=agent.api.transport=mtls"
```

The run creates no bridge network and starts no second node and no tunnel. The
agent's only API is the mTLS listener; the panel's only data-plane path to it
is `nodes.api_transport=mtls`.

The panel has no `panel.yaml` in this run: `nodes.mtls` is supplied through its
documented environment form (`SAOPANEL_NODE_MTLS_CERT_FILE`,
`_KEY_FILE`, `_CA_FILE`), the same three paths the `nodes.mtls` block carries.
The agent's `etc/agent/agent.yaml` is written into the volume before boot with
`transport: mtls`, the cert/key/client CA paths, and the advertise origin.

## 2. Checks and evidence

Every line below is a `PASS` line from the run. Panel and agent share one
stdout in this shape, so log lines are identified by their `msg`.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Binaries and temporary image built; base image unchanged | `built saopanel, saopanel-agent and the generated p8nodeset helper`; `built saopanel:p8m-mtls from saopanel:dev-review (base image unchanged, ID 341216f0161c…)` |
| 2 | CA, server cert with `SAN IP:127.0.0.1,DNS:localhost`, panel client cert; rogue CA/identity generated | `CA, server (SAN IP:127.0.0.1,DNS:localhost), panel client and rogue CA/identity generated`; `server and panel certs chain to the CA; the rogue identity does not` |
| 3 | Volume layout; agent.yaml and private keys are 0600 | `volume layout created; agent.yaml and both private keys are mode 0600` |
| 4 | Agent listens with `transport=mtls` and advertises `https://127.0.0.1:17443` | `agent HTTP API listening addr=127.0.0.1:17443 transport=mtls url=https://127.0.0.1:17443 …` |
| 5 | No tunnel client exists | `agent tunnel disabled reason="agent.api.transport=mtls"` |
| 6 | Panel loaded the `nodes.mtls` identity | `panel loaded its mTLS client identity from nodes.mtls env (…/panel.crt)` |
| 7 | Home node online, row still loopback, api_addr is the advertised https origin | `home node c7aa583ee58576f5 online with api_transport=loopback and api_addr=https://127.0.0.1:17443 (from advertise)` |
| 8 | Plaintext HTTP refused by the TLS listener, no API body | `the listener answers 400 'Client sent an HTTP request to an HTTPS server' and never an API body` |
| 9 | No client certificate fails client auth | `tlsv13 alert certificate required` |
| 10 | A client cert from another CA fails | `tlsv1 alert unknown ca` |
| 11 | A trusted client cert completes TLS; bearer gate still refuses | `a trusted client cert completes TLS; the bearer gate still answers 401 unauthenticated (mTLS is machine identity, not authorization)` |
| 12 | The DNS SAN verifies too | `the certificate's DNS localhost SAN verifies too (HTTP 401 from the same bearer gate)` |
| 13 | Before the switch, `https` is not used over the loopback transport and the agent is never called | `api_transport=loopback with an https address answers 503 agent_api_unavailable and reaches the agent zero times (no silent scheme downgrade)` |
| 14 | The row is switched to mtls through the panel's own store, then the panel restarts | `node c7aa583ee58576f5 row now has api_transport=mtls and api_addr=https://127.0.0.1:17443 (helper, panel stopped)`; `the restarted panel reads api_transport=mtls from the database` |
| 15 | `/api/v1/files` and its content endpoint answer 200 over mTLS with node-only bytes | `GET /api/v1/files and /api/v1/files/content answer 200 over mTLS and return the node marker` |
| 16 | The read is logged as an mTLS call to the https origin | `agent mtls response addr=https://127.0.0.1:17443 request_id=localhost/Z9s6yY7X4h-000008 status=200` |
| 17 | The agent logged the matching API request | `agent api method=GET path=/v1/files/content request_id=req_0f54e02487fb5bb0` |
| 18 | No panel-side agent call used plain http | `no panel-side agent call used plaintext http` |
| 19 | No tunnel connection in either direction | `no tunnel connection exists: the agent never starts one and the panel logs no tunnel data-plane line` |
| 20 | Approved write lands on the node with the reported digest | `PUT /v1/files/content wrote the node file over mTLS (sha256=f33eca7af858c224…)` |
| 21 | The agent verified the panel's signed approval and loaded its key | `agent approved the write with the panel's signed token (panel approval key loaded)` |
| 22 | The write acquired this panel's writer lease | `writer lease after the write: holder=p8m-panel epoch=1 expired=false` |
| 23 | Rogue client identity: 503, TLS handshake error, zero agent requests | `rogue client identity: panel answers 503 agent_api_unavailable, agent logs a TLS handshake error and serves zero requests`; panel log `agent mtls request failed … remote error: tls: certificate required` |
| 24 | Panel with no client identity: 503, no agent call, no tunnel | `no client identity: panel answers 503 agent_api_unavailable, never calls the agent, and opens no tunnel` |
| 25 | A server cert from another CA is refused (server identity verified) | `server identity is verified against nodes.mtls.ca_file: 503 x509 unknown authority, zero agent requests` |
| 26 | No private key, client key, api token or Bearer header in any boot log; key stays 0600 | `no private key, client key or api token in any boot log; no Bearer header; server key stays 0600` |
| 27 | Cleanup leaves no container, volume or image | `container, volume and image removed; build cache pruned`; `docker system df: no containers, no volumes, only the base images from the start of the run` |

Run footer: `P8-6 mTLS E2E PASSED (boots=5, node=c7aa583ee58576f5, image=saopanel:p8m-mtls)`.

The node id is generated by the agent on a fresh volume and changes per run; a
second full run (`KEEP=1`) passed with node `61e112a473ea96ab` and was cleaned
manually afterwards.

## 3. What the negative cases actually prove

"Fails" is not enough for a routing change; each negative names the wire that
was used and the one that was not.

- **Wrong scheme, no downgrade.** Before the row switch the panel has
  `api_transport=loopback` but the agent's `api_addr` is `https://…`. The call
  answers `503 agent_api_unavailable` and the agent's request log does not
  grow. The panel refused before the wire; it did not try plain HTTP to 17443
  and did not fall back to the tunnel.
- **Rogue client identity.** The panel presents a certificate signed by another
  CA. Go's TLS client only sends a certificate whose issuer is in the server's
  `acceptable CA` list, so the agent sees no certificate and logs
  `http: TLS handshake error … tls: client didn't provide a certificate`, while
  the panel logs `remote error: tls: certificate required`. The failed
  handshake reached the agent's port (that is the log line), and the agent's
  request log stays at zero: no HTTP request, no loopback attempt, no tunnel.
- **No client identity.** The panel still routes the node to mTLS but has no
  `nodes.mtls` files; the route installs with a nil client and answers 503.
  Startup says `node mTLS not configured; nodes with api_transport=mtls will
  answer 503`, the agent is never dialed (zero request lines), and no tunnel is
  opened.
- **Server identity.** The agent's server certificate is replaced with one
  signed by the rogue CA while the panel keeps the real `nodes.mtls.ca_file`.
  The call answers 503 and the panel log names
  `x509: certificate signed by unknown authority`. There is no
  `InsecureSkipVerify`: the panel verifies the server, not just the server
  verifying the panel.
- **Plaintext.** The listener answers a plaintext request with
  `400 Bad Request` and `Client sent an HTTP request to an HTTPS server`, never
  with an API body. The panel's own calls are all logged with
  `addr=https://127.0.0.1:17443`; no `http://127.0.0.1:17443` line exists.
- **No tunnel.** The agent logs the disabled reason once per boot and never
  logs `agent tunnel started`; the panel logs no `agent tunnel
  connected/response/stream`. The node row stays `api_transport=mtls` (the
  tunnel hub only writes `tunnel` after a real tunnel upgrade).

## 4. Switching the node row

P8-5 ships no admin HTTP setter for `nodes.api_transport`, and the registry
caches rows in memory after `Load` at startup. The acceptance therefore:

1. stops the panel container;
2. runs a generated helper (`build/.p8m-nodeset.<pid>`, built from source
   embedded in the script, deleted afterwards) that opens the panel database
   with `internal/core/store` and calls `nodehub.Registry.SetAPITransport`;
3. starts the panel again, whose registry loads `mtls`.

The helper uses the same validation and SQL as the product
(`UPDATE nodes SET api_transport=…` plus `ErrNodeNotFound`), reads back the row
and the durable `node_api_addrs` value, and prints them as JSON:

```json
{"api_transport":"mtls","api_addr":"https://127.0.0.1:17443","node_id":"c7aa583ee58576f5"}
```

No admin API, endpoint or product code was added. That is also the current
operator flow: write the row, restart the panel. A real setter/UI is the P8-4b
/P8-7 work, not this evidence.

## 5. Gates

Run with the pinned toolchain in `.toolchain` and `umask 0022`:

```text
go test ./... -count=1       exit 0; 77 packages ok, 8 with no test files
go run ./internal/tools/lintarch
                             lint-arch: 0 violation(s)
go build ./...               exit 0 (no output)
bash -n scripts/accept-p8-mtls.sh
                             exit 0
bash scripts/accept-p8-mtls.sh
                             exit 0, 5 boots, full PASS list above
KEEP=1 bash scripts/accept-p8-mtls.sh
                             exit 0, resources kept for inspection
```

No test file was added: the mTLS behaviour under test already has unit
coverage in `internal/config/agent_api_test.go`,
`internal/agentcore/api_tls_startup_test.go`, `api_advertise_test.go`,
`api_mtls_test.go`, `internal/bff/mtls_test.go`,
`internal/core/nodehub/registry_addr_test.go` and
`internal/core/nodehub/tunnel_transport_test.go`; this script is the
end-to-end proof over real sockets.

## 6. Cleanup

`scripts/accept-p8-mtls.sh` cleans up by default: container, volume, temporary
image, build cache, and the `build/p8m-mtls.<pid>` temp tree. After the final
run:

```text
$ docker ps -a
(no containers)

$ docker volume ls
DRIVER    VOLUME NAME
(no volumes)

$ docker images
saopanel:dev-review   341216f0161c
alpine:3.20           d9e853e87e55
busybox:1.36          73aaf090f3d8

$ docker system df
TYPE            TOTAL     ACTIVE    SIZE      RECLAIMABLE
Images          3         0         184.9MB   178.2MB (96%)
Containers      0         0         0B        0B
Local Volumes   0         0         0B        0B
Build Cache     5         0         59.89MB   0B
```

The only growth is the daemon's BuildKit cache for the temporary image (5
entries, 59.89 MB, reported as 0 B reclaimable after
`docker builder prune -f`). No container, volume, network or image from the
acceptance remains.

## 7. Notes and known gaps

- **`api_transport` still has no admin setter.** The acceptance writes the row
  through the panel's own store and restarts the panel. If P8-4b/P8-7 adds a
  setter, this script should use it instead of the helper.
- **Certificates are test fixtures.** The script generates a CA, a server cert
  (SAN `127.0.0.1` + `localhost`), a panel client cert and a rogue CA/identity
  with `openssl`. Issuance, rotation, CRL/OCSP and per-node panel identities
  are P8-5/P8-6 deployment work, not implemented here; the panel presents one
  client identity to every mTLS node.
- **One host, one container.** The container shares the host network namespace
  so the probe sees real TLS alerts; the agent listens on loopback only. No
  NAT, firewall, DNS-SAN or two-host path is exercised. The advertised origin
  matches the certificate SAN because both are loopback.
- **The dev image is not the production image.** `saopanel:dev-review` runs
  both processes as root (its entrypoint has no `setpriv`/`saopanel` user), so
  the product image's account split and `0640` token ownership are observed
  only as modes here, not as a privilege boundary.
- **The dev entrypoint passes `-server ws://127.0.0.1:8080/agent`.** The agent
  config wins (`config overrides -server` warning in the log) and points the
  control link at 18108. That precedence is the documented behaviour
  (config > flags), but it is why every boot logs the warning.
- **Not covered here (P8-6 remainder):** Relay-Panel, `entry_mode` relay →
  direct → relay with the control anchor, a second read-only panel and the
  cross-panel writer-lease conflict, `nct_` revocation to immediate 401,
  and browser walkthrough of relayed node pages. Certificate rotation was later
  implemented (mtime reload, SIGHUP force, fail-closed bad-file handling) and is
  covered by unit tests rather than by this acceptance run.
- **Data-plane breadth:** this run covers list/content reads and one approved
  `PUT /v1/files/content`. SSE tail, 6 MiB download streaming, 5 MiB upload and
  concurrent streams over mTLS are not exercised; the tunnel slice
  (`docs/evidence/P8-6-tunnel-e2e.md`) covers those paths, and the mTLS
  `Stream` contract is unit-tested in `internal/bff/mtls_test.go`.

## 8. Reproduce

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache GOMODCACHE=$GOPATH/pkg/mod
export GOPROXY=https://goproxy.cn,direct
bash scripts/accept-p8-mtls.sh          # clean up on exit
KEEP=1 bash scripts/accept-p8-mtls.sh   # keep container/volume/image/temp tree
```

Ports and names can be overridden: `HOST_PORT` (18108), `AGENT_PORT` (17443),
`PANEL`, `VOL`, `IMAGE`, `BASE_IMAGE`, `PANEL_ID`, `ADMIN_USER`, `ADMIN_PASS`.
The script requires `docker`, `curl`, `jq`, `openssl`, `tar` and `sha256sum`.
Its temp tree is created under `build/` (gitignored) rather than `/tmp`,
because the Docker daemon resolves bind-mount sources in its own namespace,
where this session's `/tmp` is not the workspace.

## 9. Files

- `scripts/accept-p8-mtls.sh` — new acceptance script (embedded helper source,
  five boot profiles: proper identity, rogue client, no identity, rogue server;
  the agent config is prepared in the volume).
- `docs/evidence/P8-6-mtls-e2e.md` — this document.

No product source, migration, API endpoint or Dockerfile was changed. No
`git add`/`commit` was run.
