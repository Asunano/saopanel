# P8-6 WSS/TLS cross-host E2E

Status: **passed** (2026-12-07). This is the WSS/TLS slice of the P8-6 matrix:
a panel with `panel_tls` enabled on an operator-supplied certificate, and a
second node that reaches `/agent` and `/agent/tunnel` over `wss://` while
trusting only the test CA. Relay-Panel, `entry_mode` switching, the
control-anchor handoff, a second read-only panel, revocation and the P8-5 mTLS
data plane stay out of scope and unchanged.

```text
acceptance:  scripts/accept-p8-wss.sh
checkout:    9d4a759 (worktree; the script adds no product code)
runtime:     two alpine:3.20 containers + static binaries built from this tree
docker:      29.10.1, x86_64
openssl:     3.0.22
```

## 1. Shape

```text
host 127.0.0.1:18206 (HTTP, rescue)   127.0.0.1:18443 (HTTPS, published for probes)
  |
  v
[ p8w-panel ]  bridge p8w-net 172.31.86.0/24, panel 172.31.86.10, DNS p8w-panel
  |   panel_tls :8443, cert_file/key_file from /pki (leaf pair only)
  |   /agent          <- outbound control link over wss:// (nct_)
  |   /agent/tunnel   <- outbound data plane over wss:// (nct_)
  |
[ p8w-agent-b ]  second host, own /opt/agent tree, no published port
     SSL_CERT_FILE=/pki/ca.crt, server=wss://p8w-panel:8443/agent
```

The two containers are different network namespaces and different
filesystems; they share no runtime filesystem and the node is reachable only
through its outbound WebSocket. This is the cross-host analogue the earlier
P8-6 slices use. It is **not** two physical machines and not a WAN/NAT path;
see §9 for what that leaves untested.

The panel is panel-only (no built-in agent): `GET /api/nodes` has 0 rows
before the node's Hello, the panel tree has no `etc/agent/api.token`, and
nothing listens on `127.0.0.1:7443` inside the panel container. Every node read
in this run therefore has to use the tunnel.

## 2. TLS setup

Certificates are generated per run under `build/p8w-wss.$$/pki` (gitignored
temp tree) and never committed:

```bash
# CA: RSA-2048, CA:TRUE, pathlen:0, keyCertSign+cRLSign
openssl req -x509 -new -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt \
  -sha256 -days 30 -subj "/CN=SAO P8-6 WSS Test CA" \
  -addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
  -addext "keyUsage=critical,keyCertSign,cRLSign"

# leaf: CN=p8w-panel, serverAuth, SANs from the listen/DNS requirements
openssl req -new -newkey rsa:2048 -nodes -keyout panel.key -out panel.csr \
  -subj "/CN=p8w-panel"
openssl x509 -req -in panel.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
  -out panel.crt -days 30 -sha256 -extfile panel.ext
# panel.ext:
#   basicConstraints=critical,CA:FALSE
#   keyUsage=critical,digitalSignature,keyEncipherment
#   extendedKeyUsage=serverAuth
#   subjectAltName=DNS:p8w-panel,DNS:localhost,IP:127.0.0.1,IP:172.31.86.10
```

The leaf SANs are asserted from the certificate itself, and the chain is
verified for the DNS name, the bridge IP and `127.0.0.1`:

```text
PASS server certificate SANs: DNS:p8w-panel, DNS:localhost, IP Address:127.0.0.1, IP Address:172.31.86.10
PASS leaf verifies against the test CA for DNS p8w-panel, IP 172.31.86.10 and 127.0.0.1
PASS leaf is CA:FALSE with serverAuth EKU, issued by the CA, refused by the rogue CA
PASS private keys are 0600; the panel mount holds only the leaf pair, never the CA key
```

Panel configuration (the exact YAML the script writes):

```yaml
panel_tls:
  enabled: true
  listen: 0.0.0.0:8443
  cert_file: /pki/panel.crt
  key_file: /pki/panel.key
  self_signed: false
```

Trust distribution is deliberately asymmetric:

- the panel mounts `pki/server` (leaf cert + key, key 0600) only;
- the node mounts `pki/trust` (CA certificate, 0644) and reads it through
  `SSL_CERT_FILE=/pki/ca.crt` — the system CA store is not modified;
- the CA private key exists only on the host, never in a container;
- the rogue CA used for the negative case lives in a separate mount.

`panel_tls` is additive by design: the HTTP listener on `:8080` keeps serving
as the documented rescue path. That is asserted, and it is also the main
deployment caveat in §9 (enabling TLS does not close the plaintext port).

## 3. Panel TLS evidence

```text
PASS panel HTTPS listening on 18443 with cert_source=external self_signed=false
PASS GET /healthz over TLS: {"enabled":true,"running":true,"listen":"0.0.0.0:8443","cert_source":"external","self_signed":false,"cert_file":"/pki/panel.crt"}
PASS the plain HTTP listener on 18206 still answers 200 (the documented rescue path)
PASS s_client: TLS handshake OK, version=TLSv1.3, peer CN=p8w-panel, chain verified
```

The startup line is the panel's own record that it used the supplied pair
rather than the generated fallback:

```text
msg="panel HTTPS listening" listen=0.0.0.0:8443 cert_source=external self_signed=false
```

`openssl s_client -verify_return_error` reports `Verification: OK` and the
panel leaf; the negotiated version in this run was TLSv1.3.

## 4. Plaintext is refused, and verification is not optional

```text
PASS plaintext HTTP to 18443 -> 400 "Client sent an HTTP request to an HTTPS server."
PASS client verification: DNS p8w-panel and IP 127.0.0.1 accepted, wrong name and rogue CA refused
```

Four independent negatives, all over the same listener:

| Negative | Result |
|---|---|
| `curl http://127.0.0.1:18443/healthz` | `400`, body `Client sent an HTTP request to an HTTPS server.` |
| `curl --cacert rogue-ca.crt https://127.0.0.1:18443/...` | client refuses the chain |
| `curl --cacert ca.crt --resolve p8w-wrong:18443:127.0.0.1 https://p8w-wrong:18443/...` | hostname mismatch; no wildcard or IP fallback |
| agent with `server=ws://p8w-panel:8443/agent` | `websocket: bad handshake (http 400)`, never reaches `/agent` |

The panel's own log records the plaintext attempts at the TLS layer, which is
where a WSS endpoint has to reject them:

```text
msg="http: TLS handshake error ...: client sent an HTTP request to an HTTPS server"
```

## 5. The node connects over WSS

Enrollment is out of band and over HTTPS (the admin session itself only works
through the TLS listener with the test CA):

```text
PASS administrator created via /api/auth/setup over TLS
PASS login as admin over TLS succeeded
PASS panel is panel-only: GET /api/nodes has 0 rows before the node's Hello
PASS POST /api/nodes/enroll -> 201 enrollment_id=ne_2832… prefix=enr_Orcvna5J (plaintext withheld)
PASS GET /api/nodes after enroll: 0 rows (the row appears only after the WSS Hello)
PASS panel approval public key published (sha256=2fd8c30c…)
```

The node was started with `SSL_CERT_FILE=/pki/ca.crt` and
`server=wss://p8w-panel:8443/agent`:

```text
PASS agent control link up over WSS: msg="link up" node_id=p8w-b ... server=wss://p8w-panel:8443/agent
PASS agent tunnel up over WSS: msg="agent tunnel started" url=wss://p8w-panel:8443/agent/tunnel api_addr=http://127.0.0.1:7443 (no query, no token)
PASS panel sockets: 2 established from 172.31.86.2 on :8443 (TLS), 0 on :8080
```

The last check is structural rather than log-based: inside the panel container
there are exactly two `ESTABLISHED` sockets from the node's bridge address on
`:8443` (`0x20FB`) — the control link and the tunnel — and none on the
plaintext `:8080` (`0x1F90`). Since `:8443` is the TLS listener (proven by
`s_client` and by the plaintext rejection above), both upgrades are WSS.

## 6. CA trust is what makes it work

Three negative nodes run the same binary against the same endpoint:

```text
PASS rogue CA node refused: err="dial: tls: failed to verify certificate: x509: certificate signed by unknown authority"
PASS node without SSL_CERT_FILE refused by the system roots: err="dial: tls: failed to verify certificate: x509: certificate signed by unknown authority"
PASS plaintext ws:// to the TLS port refused: err="dial: websocket: bad handshake (http 400)"
PASS no negative-test node reached /agent or created a row; no plaintext fallback exists
```

Both the rogue-CA node and the no-bundle node fail the handshake before any
HTTP request; the plaintext node gets a 400. In all three cases the panel's
`agent connected` count and `GET /api/nodes` row count are unchanged, so there
is no registry entry, no partial Welcome and no downgrade to plaintext.

## 7. Credential, transport mark and tunnel data

```text
PASS node p8w-b online/active, api_transport=tunnel, credential_prefix=nct_BtEPSMAB epoch=1
PASS token file replaced by nct_: prefix=nct_BtEPSMAB length=47 sha256=638b227e… mode=600 root:root
PASS panel-only host: no local agent token and no 127.0.0.1:7443 listener
PASS GET /api/nodes/p8w-b/v1/files answered 200 and lists tunnel-marker.txt
PASS GET /v1/files/content returned the node marker byte for byte through the tunnel
PASS PUT /v1/files/content over the tunnel wrote the node file (sha256=441e45a3…)
PASS writer lease after the write: holder=p8w-panel epoch=1 expired=false
```

The read lists and returns a marker that exists only in the node's data
directory; the panel cannot answer it from a local agent (no token, no
listener), and the panel log attributes it to the tunnel
(`agent tunnel response node=p8w-b status=200`). The approved write crosses
the same tunnel, its `sha256` matches the file on the node's bind mount, and
the node's writer lease goes to `p8w-panel`.

## 8. Tunnel down, reconnect, hygiene

```text
PASS node stopped: the same read answers 503 agent_api_unavailable (no loopback fallback)
PASS both WSS links reconnected on the persisted nct_ (sha256 unchanged, epoch 1, no re-enrollment)
PASS no nct_/enr_ (shape or plaintext), no Bearer header, no key material, no token in argv
```

Stopping the node closes the tunnel; the same read answers `503
agent_api_unavailable` and the panel logs `agent tunnel required but not live;
refusing loopback`, so the missing WSS link is never replaced by a loopback
call. Restarting the node reconnects both links with the persisted `nct_`: the
token prefix and sha256 are unchanged, the credential epoch stays 1, and no
re-enrollment happens.

The hygiene scan is count-free: it greps both container logs for the
credential shape (`(nct_|enr_)` + 20 base64url characters), for the exact
`enr_`/`nct_` plaintext via `grep -F`, for `Authorization: Bearer`, for
`PRIVATE KEY`, for `?` in the WSS URLs, and it reads `/proc/1/cmdline` in the
node container. All are empty; the token lives in a 0600 file and rides only
in the `Authorization` header.

## 9. Cleanup

The script cleans up by default: the four containers, the bridge, and the temp
tree are removed; the containers use bind mounts, so no volume is ever
created, and no image is built or pulled (the runtime userland is the
`alpine:3.20` that was already on the daemon).

```text
PASS containers, bridge and temp tree removed; no image or volume was created
Images=3
Containers=0
Local Volumes=0
```

After the final run the daemon state matched the start of the run:

```text
$ docker ps -a --format '{{.Names}}'
(no containers)
$ docker network ls --format '{{.Name}}'
bridge
host
none
$ docker volume ls -q
(no volumes)
$ docker images --format '{{.Repository}}:{{.Tag}}'
saopanel:dev-review
alpine:3.20
busybox:1.36
```

`KEEP=1 bash scripts/accept-p8-wss.sh` keeps the panel, the node and the three
negative containers for inspection.

## 10. Regression gates

Run with the pinned toolchain and `umask 0022` (the setting the earlier
evidence documents prescribe):

```text
bash -n scripts/accept-p8-wss.sh                       syntax ok
bash scripts/accept-p8-wss.sh                          exit 0, 35 PASS lines
go test ./... -count=1                                 exit 0; 78 packages ok
go run ./internal/tools/lintarch                       lint-arch: 0 violation(s)
```

Two observations about the shared worktree, for whoever runs these gates next:

- The session's default umask is 0077. Under it, `internal/backup`
  (`mode = -rw-------`) and `internal/paneltls`
  (`TestBadPrivateKeyPermissionsRejected`) fail because `os.WriteFile` masks
  the test's intended 0644 to 0600. Both pass with `umask 0022`; it is the
  umask, not the code, that changes the result.
- The working tree was being edited by other P8 slices during this run. Intermediate
  full runs failed `internal/agentcore`
  `TestAPIMTLSReloadsServerCertAndClientCA` under load while it passed in
  isolation; after that slice's edits settled (api_server.go mtime 06:23), the
  final full run above is green. Nothing in this slice touches Go code.

The acceptance itself ran three times from a clean daemon state; every run
produced the same 35 PASS lines, differing only in per-run credentials, key
digests and timestamps.

## 11. Remaining deployment inputs and honest gaps

To reproduce this on real hosts, an operator still has to supply:

1. **A name in the certificate.** The agent's `server` URL host (DNS name or
   IP) must be a SAN in the panel leaf. Here it was `p8w-panel` plus
   `127.0.0.1` and the bridge IP; a public deployment needs its real DNS name.
2. **Certificate files and permissions.** `panel_tls.cert_file` /
   `key_file`; the key must be 0600 and not group/other-accessible (the panel
   refuses otherwise). Changing the files requires a panel restart: the panel
   TLS service has no hot reload in this slice.
3. **CA distribution to every node.** Either `SSL_CERT_FILE=<ca bundle>` in
   the agent unit (what this run used) or the CA installed in the host trust
   store. Intermediates must be in the bundle. Nodes do not learn the CA from
   enrollment.
4. **Reachability.** Nodes need outbound TCP to the panel's 8443. The plain
   HTTP listener on 8080 stays up by design as the rescue path; on a real host
   it has to be firewalled or fronted, because enabling `panel_tls` does not
   disable it.
5. **Rotation and renewal.** Certificate issuance/renewal for the panel
   listener is deployment work in this slice (no ACME wiring, no hot reload);
   replacing a pair is: write the files, restart the panel, verify
   `/api/health.panel_tls`.
6. **Clock and token TTL.** The handshake is TLS + bearer auth; hosts need
   sane clocks for certificate validity, and enrollment tokens keep their TTL.

Not covered by this slice, and not claimed as verified:

- two physical hosts over a WAN/NAT path (the run uses two containers on one
  daemon);
- mTLS as the data plane (P8-5) — the tunnel here is server-auth TLS only, and
  the agent's HTTP API stays loopback plaintext;
- Relay-Panel, `entry_mode` switching, control-anchor handoff, a second
  read-only panel, revocation, and the cross-panel writer-lease conflict;
- certificate rotation/expiry, ACME issuance, OCSP/CRL;
- load/soak, concurrency limits and large-body transfer over WSS (the plain
  `ws://` slice covered 5 MiB upload / 6 MiB download; WSS adds framing cost
  but this slice does not re-measure it);
- the browser UI over HTTPS (`curl`/API only).

## 12. Reproduce

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache GOMODCACHE=$GOPATH/pkg/mod
export GOPROXY=https://goproxy.cn,direct
umask 0022
bash scripts/accept-p8-wss.sh            # cleans up on exit
KEEP=1 bash scripts/accept-p8-wss.sh     # keep for inspection
```

Ports/names can be overridden: `HOST_PORT`, `TLS_PORT`, `PANEL`, `AGENT_CT`,
`NET`, `SUBNET`, `PANEL_IP`, `NODE_ID`, `ADMIN_USER`, `ADMIN_PASS`. Both
published ports bind `127.0.0.1` only.
