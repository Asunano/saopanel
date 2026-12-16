# P8-6 two-panel E2E: Host Relay-Panel, direct B, control anchor, writer lease

Status: passed. This is the two-panel slice of P8-6: panel A (master) and panel
B (secondary) run as two containers on one private Docker network, each with
its own volume, panel identity, user database and built-in agent. A's node
table gets a row for B's agent identity and configures it as the Relay-Panel:

```text
entry_mode  = relay
public_url  = http://panel-b:8080
relay_host  = relay-b.test
```

The run then verifies the browser relay Host, direct B access, the
operational control anchor (restart required, no live rebind) and the
node-level writer lease, including a seeded cross-panel conflict/force. No
production code, migration or P7 table was changed.

```text
acceptance:  scripts/accept-p8-two-panel.sh
checkout:    9d4a759 (+ uncommitted P8 work, not committed)
base image:  saopanel:dev-review (ID 341216f0161cd9fbd2c2b7f9ab2eafbfc832adbbb592d1369bd040b3ae4b0ede, never modified)
formal image: saopanel:formal-latest is absent before and after the run
test image:  saopanel:p8t-two-panel (built from this checkout, removed on exit)
docker:      29.10.1, x86_64
run:         bash scripts/accept-p8-two-panel.sh  -> exit 0
final ids:   panel A node 147fb243bab1dbbd, panel B node 3b0b74503bb2e265
boots:       A=3 (initial + two restarts), B=1
```

## 1. Shape

```text
internal Docker network p8t-two-net (--internal, no published ports)
  |
  +-- p8t-two-panel-a   volume p8t-two-panel-a-root   panel.id=panel-a
  |     panel + built-in agent (home node 147fb243bab1dbbd)
  |
  +-- p8t-two-panel-b   volume p8t-two-panel-b-root   panel.id=panel-b
  |     panel + built-in agent (home node 3b0b74503bb2e265)
  |     own SQLite database, own users, own Ed25519 key
  |
  +-- p8t-two-client    sleep container; the static p8http shim makes every
                        request from inside the private network
```

A's node row for B is an **import**, not an enrollment: the script reads B's
real `agent.id` from B's home node and calls `POST /api/nodes` on A with that
id. A never receives a B credential, B's agent never connects to A, and B's
panel is a complete write-capable panel (not a read-only replica). That is the
topology the goal asks to document: B owns B's agent, so A's Relay-Panel entry
is browser HTTP only.

The client container exists because the stale base image has no `curl` or
`jq`, and the network is intentionally unreachable from the host. A generated
static Go shim (`p8http`, built under `build/`, never shipped) is the curl
substitute: status on stdout, body/headers under the mounted temp tree, a JSON
cookie jar, explicit `Host`, and redirects recorded instead of followed.

## 2. Checks and evidence

Every row below is a `PASS` line from the final (cleanup) run of
`scripts/accept-p8-two-panel.sh`.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Current checkout built into a temporary image; base image byte-identical | `built saopanel, saopanel-agent and the two generated helpers from the current checkout`; `built saopanel:p8t-two-panel from saopanel:dev-review (base image unchanged, ID 341216f0161c…)` |
| 2 | Two panels on an internal network, no published ports | `internal network p8t-two-net created; client container attached; no ports published` |
| 3 | Distinct panels and distinct agents, each online | `panel A home node 147fb243bab1dbbd and panel B home node 3b0b74503bb2e265 are distinct agents, each online in its own panel` |
| 4 | Distinct lease identities | `each panel has its own lease identity: A=panel-a, B=panel-b` |
| 5 | A gets a row for B's agent identity | `A reserved node 3b0b74503bb2e265 for B's agent identity (201; import, no A-side enrollment)` |
| 6 | Relay-Panel entry persisted | `node 3b0b74503bb2e265: entry_mode=relay public_url=http://panel-b:8080 relay_host=relay-b.test` |
| 7 | `Host: relay-b.test` returns B's SPA root byte for byte | `A with Host: relay-b.test returns B's SPA root byte for byte (sha256=4a4553b8f8ad)` |
| 8 | SPA root paths stay `/assets/…`; no `/relay/{id}` prefix | `SPA root paths stay absolute /assets paths; neither body nor headers carry a /relay/{id} prefix (src="/assets/index-Dk4Z1QRL.js")` |
| 9 | Relay API is B's own origin, not A's two-node view | `relay /api/auth/session and /api/nodes are B's own origin (count=1, home=3b0b74503bb2e265), not A's two-node view` |
| 10 | B's cookies pass through unchanged | `B's Set-Cookie passes through the relay unchanged: names [saopanel_csrf sp_session ] Path=/, HttpOnly session, SameSite=Strict, no Domain/Secure` |
| 11 | Unknown Host is A's normal route; B is not proxied | `unknown Host is A's normal route (count=2, no proxy): B's /api/nodes log count did not move (4)` |
| 12 | The retired `/relay/{id}/` path is a 404, not a proxy | `/relay/{id}/ remains retired: 404 relay_path_proxy_removed, no proxy to B` |
| 13 | Direct B access | `http://panel-b:8080 answers directly with B's root and B's one-node API (no A in the path)` |
| 14 | A's approved write acquires A's lease | `A's approved write landed on node 147fb243bab1dbbd (sha256=3aa59a10a2b3) and acquired holder=panel-a epoch=1` |
| 15 | B's direct approved write acquires B's lease in B's own database | `B's direct approved write landed on node 3b0b74503bb2e265 and acquired holder=panel-b in B's own database` |
| 16 | B's direct force route works in B's database | `B's direct force route keeps the lease on panel-b and bumps the epoch to 2` |
| 17 | A foreign holder is visible on B's node in A after an A restart | `panel A restarted and reads node 3b0b74503bb2e265 with the seeded foreign holder without losing its own home node` |
| 18 | Control anchor refuses a foreign live lease with 423 | `control-anchor answers 423 node_write_lease_conflict with holder=panel-b epoch=1 (no fake handoff)` |
| 19 | A's explicit force takeover moves the lease with a new epoch | `A's explicit force takeover moved the lease to panel-a with epoch 2 (bumped from 1)` |
| 20 | Control anchor persists the desired panel and keeps the entry fields | `control-anchor persists control_panel_id=panel-b, keeps relay entry fields and returns restart_required=true` |
| 21 | A releases its own lease | `after the anchor, A's B row has control_panel_id=panel-b and no writer lease (A released its own row)` |
| 22 | Desired panel survives an A restart; relay still serves B | `A restart preserved control_panel_id=panel-b on node 3b0b74503bb2e265 and the relay still returns B's root` |
| 23 | No live rebind; A still sees B offline/pending | `no live rebind: B's agent stayed with B (connections=1, presence=online); A still shows B as offline/pending with has_agent_api=false and no B session or tunnel` |
| 24 | A's data-plane call for B does not cross the relay | `A's BFF read for node 3b0b74503bb2e265 answers 503 agent_api_unavailable (the browser relay is not a data plane)` |
| 25 | A holds no B credential | `A holds no B node credential (epoch=0, no prefix), so A never received an nct_ for B's agent` |
| 26 | B's built-in agent tunnels only to B (global token refused) | `B's built-in agent tunnels only to B (its global token is refused by /agent/tunnel); A never appears as its target` |
| 27 | No B enrollment, tunnel or agent session in A | `A's relay Host proxied browser HTTP only: zero B enrollments, zero B tunnels, zero B agent sessions in A's logs` |
| 28 | B direct still works while A is stopped | `http://panel-b:8080 still answers with B's one-node API while A is stopped` |
| 29 | Cleanup and no residue | `containers, client, network, volumes and the temporary image removed; build cache pruned`; `Docker container/volume/network/image lists match the pre-run baseline (no residue)` |
| 30 | Base/formal images untouched | `base image saopanel:dev-review is unchanged (341216f0161c…); formal image is still absent/unchanged` |

Run footer:

```text
P8-6 two-panel E2E PASSED (boots_a=3, boots_b=1, node_a=147fb243bab1dbbd, node_b=3b0b74503bb2e265, image=saopanel:p8t-two-panel)
```

Node ids are generated per fresh volume and change on every run; the ids above
are from the final run only.

## 3. What the relay checks actually prove

The relayed root is compared by sha256 against the **direct** B root, not
against a known string: A returned exactly the bytes B returned
(`4a4553b8f8ad…`). The SPA's first asset is `src="/assets/index-Dk4Z1QRL.js"`;
neither the body nor the response headers contain `/relay/`.

The relay is not A's route with B's body pasted in: B has exactly one node
(its own agent), A has two (its own + the imported B row). The session and
node endpoint through `Host: relay-b.test` return B's one-node view with B's
home id, so the request reached B's own auth/DB. B's login also succeeds
through the relay Host, and the returned `Set-Cookie` names/attributes are
B's own: `saopanel_csrf` and `sp_session`, `Path=/`, the session cookie
`HttpOnly`, `SameSite=Strict`, no `Domain`, no `Secure` on plain HTTP. A does
not rewrite them.

The unknown-Host control is deliberately different: `Host: unknown.test` to A
returns A's own two-node list, and B's `/api/nodes` request count does not
move. A `/relay/{id}/…` request still answers `404 relay_path_proxy_removed`;
the retired path is not a hidden proxy.

## 4. Control anchor and writer lease

The sequence is the product contract from P8-4b2b, run end to end against a
real second panel:

1. A's approved file write on its own node acquires
   `holder_panel_id=panel-a`, `epoch=1`.
2. B's direct approved file write on its own node acquires
   `holder_panel_id=panel-b` in **B's** database; B's direct force route then
   bumps that lease to epoch 2.
3. A restart reads a **seeded** foreign holder `panel-b` on B's node.
4. `PUT /api/nodes/{B}/control-anchor {panel_id: "panel-b"}` answers
   `423 node_write_lease_conflict` with the holder, epoch and expiry. The
   anchor was not moved while another panel held the lease.
5. `POST /api/nodes/{B}/writer-lease/force` moves the lease to A with epoch 2,
   proving the explicit takeover path and the epoch bump.
6. The retried control anchor answers `200`, `restart_required: true`,
   `control_panel_id=panel-b`, with `entry_mode/public_url/relay_host`
   unchanged, and A's lease row is gone.
7. A restarts again: the row still says `control_panel_id=panel-b`, and the
   relay still returns B's root.
8. Throughout, B's agent stays connected to B; A's B row stays
   `presence=offline`, `lifecycle=pending`, `has_agent_api=false`. A did not
   restart or rebind B's agent; the response's `restart_required` is the
   honest contract, not a fake "switched".

The desired panel in this run is `panel-b`, the panel that already owns B's
agent: that is the coherent state for this topology. The endpoint still has to
release A's writer lease, persist the desired value, keep the relay entry
fields and return `restart_required`; all four are asserted above.

### 4.1 The seeded cross-panel step, stated plainly

A writer lease is a row in one panel's SQLite database. Panel A and panel B
are independent panels with independent databases in this topology, so a
*live* lease conflict between them is not representable: B's real lease lives
in B's database, and A cannot read it (and vice versa). The script therefore
records `panel-b` as the foreign holder of B's node in A's database with the
same production call the admin force route uses
(`nodehub.Registry.ForceWriterLease`, actor
`p8-two-panel-acceptance-seed`), then exercises A's real HTTP
control-anchor/force routes. The run prints:

```text
INFO seeded foreign lease (test-only): node=3b0b74503bb2e265 holder=panel-b epoch=1 (source: nodehub.Registry.ForceWriterLease)
SKIP live cross-panel writer-lease conflict is not representable with independent panel databases; the seeded holder exercises A's real control-anchor/force routes
```

This is a genuine remaining gap, not a pass claim for live cross-panel
coordination: see §6.

## 5. nct/tunnel answer for this topology

Both panels' built-in agents start in the container's loopback shape: they
read the panel's global `state/node.token`, connect `/agent`, and their tunnel
client dials `ws://127.0.0.1:8080/agent/tunnel`. The panel refuses that global
token at `/agent/tunnel` (`bearer is not a node credential`), which is the P8
rule that a tunnel needs a per-node `nct_` issued by enrollment. No `nct_`
exists for either built-in agent in this run.

Consequences, all observed:

- B's built-in agent log says
  `agent tunnel started url=ws://127.0.0.1:8080/agent/tunnel` (B's own panel)
  and B logs `agent tunnel rejected … bearer is not a node credential`; it
  never targets A.
- A's node row for B has `credential_epoch=0`, no `credential_prefix`; A never
  received an `nct_` for B. There is no A-side `agent enrollment` line for B.
- A's BFF read `GET /api/nodes/{B}/inventory` answers `503
  agent_api_unavailable`; it does not tunnel or loop back into B's agent.
- The Relay-Panel path is browser HTTP: A's agent-facing data plane is not
  involved at all. This is why the answer to “does A's relay Host tunnel B's
  agent?” is no.

The P8-6 tunnel data plane itself (`/agent/tunnel` for an enrolled remote node)
is covered by `scripts/accept-p8-tunnel.sh`, not by this two-panel run.

## 6. Remaining gaps and honest limits

1. **Live cross-panel lease coordination is not testable here.** The lease is
   panel-side (`node_writer_leases` in the panel database), and the two
   panels have independent databases. The conflict/force rows above are
   seeded into A's database through the production repository call, then
   driven through A's real HTTP routes. A future shared-DB or agent-side
   lease would be needed to test a live two-panel conflict.
2. **No real DNS or TLS for `relay-b.test`.** The test sends the Host header
   directly on plain HTTP; DNS and the certificate for the relay Host remain
   deployment input, as P8-4b2b says. `public_url` is the internal
   `http://panel-b:8080` target, not a public origin.
3. **B is not configured with `relay-b.test` as its canonical public
   origin.** The SPA happens to emit root-relative assets and host-only
   cookies, which the relay preserves. Any absolute link B generates would
   still point at its internal target until B is configured with the relay
   Host; this run does not exercise such a link.
4. **A's B row is an imported identity, not an enrollment.** A has no B
   credential, no tunnel and no data-plane management of B; that is the
   documented topology, not a substitute for the P8-6 tunnel/mTLS slices.
5. **The formal image is absent.** The temporary image is current binaries
   over the stale `saopanel:dev-review` base; the base and formal images were
   not modified.
6. **No code changes.** This run found no product bug in the relay Host,
   control-anchor or lease paths. The only environment issue was the
   repository's default root umask: `go test ./...` fails two permission-mode
   tests (`internal/backup`, `internal/paneltls`) when run with umask 077;
   with the documented `umask 0022` they pass (see §7). That is a test-run
   environment fact, not a P8 code defect.

## 7. Regression gates

Run with the pinned toolchain under `umask 0022`:

```text
go test ./... -count=1
    exit 0; 77 packages ok, 8 with no test files, 0 FAIL lines
    (local gate log; build/ is gitignored)

go run ./internal/tools/lintarch
    lint-arch: 0 violation(s)

bash -n scripts/accept-p8-two-panel.sh
    syntax ok; the full Docker run above exited 0
```

The first baseline run (before rerunning with umask 0022) failed only
`internal/backup` (`mode = -rw-------`, wants 0640) and `internal/paneltls`
(`TestBadPrivateKeyPermissionsRejected`, root ignores the 0000-mode key). Both
are umask/permission-environment tests, not P8 changes; the 0022 run is the
gate result above.

## 8. Cleanup evidence

Default run (`KEEP` unset) removes both panels, the client, the network, both
volumes, the temporary image, the build cache and the whole
`build/p8t-two-panel.*` temp tree. After the final run:

```text
$ docker ps -a --format '{{.Names}} {{.Status}}'
silly_carver Up …                 # pre-existing, not this run

$ docker volume ls
(no volumes)

$ docker network ls
bridge / host / none only; no p8t-two-net

$ docker images
saopanel:dev-review 341216f0161c
alpine:3.20         d9e853e87e55
busybox:1.36        73aaf090f3d8

$ docker image inspect saopanel:formal-latest
(absent, as before the run)

$ ls -d build/p8t-two-panel.*
(no temp tree)
```

The script compares the container/volume/network/image lists against the
pre-run baseline and fails if any list changes. `docker system df` ends with
the pre-existing `silly_carver` as the only container, no local volumes, three
images and the daemon's build cache; the temporary image's cache was pruned.

No `git add` and no commit were made. The only new files are
`scripts/accept-p8-two-panel.sh` and this document; no migration, P7 table or
production code was touched.
