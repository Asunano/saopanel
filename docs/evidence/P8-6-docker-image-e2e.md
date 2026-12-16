# P8-6 Docker image build/load E2E: archive upload through the agent inbox

Status: passed. This slice proves the image-archive path end to end against a
real Docker Engine, with a host agent (not a container) as the privileged half
and a host panel joined to it only by the control link and `/agent/tunnel`.

It closes the gap left by `docs/evidence/P8-6-upload-e2e.md`: that slice moved a
generic 70 MiB file through the chunked protocol, but never fed one to
`docker build` or `docker load`. This run does exactly that: a build context and
a `docker save` archive enter through `POST /api/v1/images/uploads`, land only in
the agent's `state/images/inbox`, and are consumed by the build/load actions.
The panel never receives or stages the bytes.

```text
acceptance:  scripts/accept-p8-docker-image.sh
checkout:    master 9d4a759 + uncommitted P8 image-upload/build/load work
             (nothing added or committed by this run)
host:        Docker 29.10.1, x86_64, /var/run/docker.sock
base image:  saopanel:dev-review (ID 341216f0161c…, unchanged)
run:         2026-12-07T05:06Z, exit 0, 51 PASS lines, 0 FAIL, ~29 s
```

## 1. Shape

```text
host 127.0.0.1:18117
  |
  v
[ saopanel ] host process, root <tmp>/panel, uid 0, docker.enabled: true
  |   the panel generated state/node.token; it never received or read an
  |   agent api.token. A POST /api/v1/images/uploads on this panel has no
  |   local credential with which to answer a direct loopback call; the node
  |   row is api_transport=tunnel, so the BFF's chunk proxy must cross
  |   /agent/tunnel.
  |
  |  /agent          <- outbound control link (nct_) for docker.manage calls
  |  /agent/tunnel   <- outbound data plane (nct_) for upload chunks
  |
  v
[ saopanel-agent ] host process, root <tmp>/agent, uid 0, not a container
  |   owns /var/run/docker.sock; the panel process has no docker.sock fd.
  |   inbox: <tmp>/agent/state/images/inbox (0700; one 0600 archive at a time)
  |
  v
host Docker Engine (29.10.1)
```

The node enrols out of band (`POST /api/nodes/enroll` → 201 `enr_`), receives
`nct_` in Welcome, persists it at `agent/etc/agent/token` (0600) and dials both
WebSockets. `api_transport=tunnel` after the first tunnel connection, credential
epoch 1. The panel's approval public key is provisioned into the agent's
`etc/agent/panel_ed25519.pub` by file, because the run has no built-in agent to
publish it through a shared root.

## 2. Endpoint reality: the route names in the task vs the checkout

The task names `/api/v1/images/build`. **There is no such route in this
checkout.** The image build/load actions are panel-module routes, and the web
client uses the same names (`web/src/api/docker.ts`):

| Action | Actual route | Body |
|---|---|---|
| upload init | `POST /api/v1/images/uploads` (also `/api/nodes/{id}/v1/images/uploads`) | `{kind,filename,size,sha256}` |
| upload chunk | `PUT /api/v1/images/uploads/{id}/chunks/{index}` | raw bytes |
| upload complete | `POST /api/v1/images/uploads/{id}/complete` | empty |
| upload cancel | `DELETE /api/v1/images/uploads/{id}` | empty |
| build | `POST /api/docker/images/build?tag=…&dockerfile=…` | `{path}` |
| build status | `GET /api/docker/images/build/status` | — |
| build cancel | `POST /api/docker/images/build/cancel` | — |
| load | `POST /api/docker/images/load` | `{path}` |

`/api/v1/images` exists only as the agent's image **list** read; a `POST` there
is not a build. The acceptance uses the real build/load routes and leaves the
question of a `/api/v1/images/build` alias to the API owner — adding one is a
new route, not a bug fix in this slice.

## 3. Checks and evidence

Run: `bash scripts/accept-p8-docker-image.sh` (exit 0). Every line below is a
`PASS` line from that run.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Docker daemon reachable, base image present, starting sets captured | `docker 29.10.1, socket /var/run/docker.sock, base saopanel:dev-review ID 341216f0161c…`; `starting state: 3 image(s), 0 container(s), 0 volume(s)` |
| 2 | Source guard: the panel has no archive path, the agent inbox is the only entry | `source guard holds: upload chunks hand r.Body to the BFF; build/load take a path only; the agent inboxFile is the sole entry` |
| 3 | Both binaries built from the current checkout | `built saopanel and saopanel-agent from the current checkout` |
| 4 | Host panel healthy; approval key published | `panel healthy at http://127.0.0.1:18117/healthz (host pid 202, root …/panel)`; `panel approval key published at etc/agent/panel_ed25519.pub` |
| 5 | Fresh panel, admin setup + login | `administrator created via /api/auth/setup`; `login as admin succeeded` |
| 6 | One-shot enrollment, node online, tunnel, home | `POST /api/nodes/enroll -> 201 enrollment_id=ne_21ab93a4… node=p8i-image-node token=enr_…`; `node p8i-image-node online/active api_transport=tunnel credential_epoch=1 home` |
| 7 | `enr_` replaced by `nct_`; no re-enrollment | `enr_ was replaced by nct_rSBM34st… in …/agent/etc/agent/token`; `panel log: agent tunnel connected node=p8i-image-node` |
| 8 | The panel has no local agent credential | `the panel has no etc/agent/api.token: the BFF must use the tunnel (loopback would 401)` |
| 9 | The agent is a host process, uid 0; the panel is a separate host process | `agent pid 252 is a host process (same PID ns), uid 0, not a container`; `panel pid 202 is a separate host process` |
| 10 | `docker` is enabled and the agent reaches the real Engine; the panel holds no socket | `GET /api/docker/status: enabled=true available=true version=29.10.1 node=p8i-image-node`; `panel process holds no docker.sock fd; Engine calls are the agent's` |
| 11 | Small context init: 8 MiB chunks, one chunk, 240 bytes | `init 201 upload_id=0d7147c7… chunk_size=8388608 chunks=1 size=240` |
| 12 | Chunk accepted and complete verifies size/hash | `all 1 chunks accepted; staged bytes == 240`; `complete 200 path=…/agent/state/images/inbox/0d7147c7…-context.tar.gz sha256=7059b3298179…` |
| 13 | The archive exists only under the agent root; the panel root has no `state/images` and no tar | `the archive exists only at …/agent/state/images/inbox/… (panel root still has none)` |
| 14 | Build consumes the returned inbox path and a tag; 202 then done | `POST /api/docker/images/build?tag=p8i-e2e-…:build -> 202`; `build done and image …:build exists on the host (sha256:907547e9…)` |
| 15 | The image really contains the context file | `docker cp …:build:/hello.txt matches the uploaded context byte for byte` |
| 16 | Save archive: 13 824 bytes; tag removed before load | `docker save …:build -> image.tar (13824 bytes, sha256=0f1f215c905e…)`; `removed …:build; the tag is absent before /images/load` |
| 17 | Load upload + `POST /api/docker/images/load`; same image ID restored | `image tar complete 200 path=…/agent/state/images/inbox/…-image.tar sha256=0f1f215c905e…`; `POST /api/docker/images/load -> 200 loaded=p8i-e2e-…:build bytes=13824`; `reloaded image ID sha256:907547e9… matches the built ID; the agent consumed the inbox tar` |
| 18 | Build path outside the inbox is refused | `build path /etc/passwd -> 422 docker_request_invalid (文件不在面板目录内)` |
| 19 | Load path outside the inbox is refused | `load path …/agent/etc/agent/agent.yaml -> 422 docker_request_invalid` |
| 20 | A half-received `.part` staging file cannot be built | `a half-received staging file cannot be built: 422 docker_request_invalid` |
| 21 | Cancel removes exactly the staged chunk and the session is not resurrected | `cancel 200: cancelled=true bytes_removed=8388608; a later chunk is 404 upload_not_found` |
| 22 | >64 MiB context enters as 9 chunks of 8 MiB, completes with the declared hash | `generated 65 MiB build context (sha256=c28bc0f46d4d…, 9 chunks of 8 MiB)`; `large context init 201 … chunks=9 size=68168800`; `large context complete 200 … sha256=c28bc0f46d4d…` |
| 23 | The >64 MiB context builds; the image is >64 MiB | `large build done image_id=sha256:53cb428e14dd… size=136344965 bytes (> 64 MiB)` |
| 24 | Build/load consume their inbox archive; the panel still has no archive | `the agent consumed …; the inbox is empty again`; `the panel root still has no state/images and no archive after every transfer` |
| 25 | Base image unchanged; cleanup restores the starting Docker sets | `base image saopanel:dev-review unchanged (ID 341216f0161c…)`; `cleanup restored the Docker sets: 3 pre-existing image(s), containers/volumes/networks unchanged`; `no p8i-e2e-… tag remains` |

Notes on the observation lines:

- The small build's progress JSON carried `image_id` empty in this run
  (`INFO build progress carried no image_id; host inspect is authoritative`);
  the tag existed and `docker image inspect` returned
  `sha256:907547e9…`. The large build did report
  `image_id=sha256:53cb428e14dd…`. This is an observation, not a failed
  assertion: the acceptance treats the host's tag/inspect as the truth. A short
  retry around `imageManager.lookupTag` would make the progress field reliable;
  that would be a production change and was not made under this slice's
  "no production changes unless a real bug" rule.
- `65 MiB` is 68 168 800 bytes of tar.gz output; the random `blob.bin` is
  65 MiB, so gzip does not shrink it. Nine 8 MiB chunks: eight full chunks plus
  1 MiB and change.
- The build log is a normal BuildKit log; the resulting image is a manifest list
  with an attestation. `docker save` / `load` round-trips it with the same ID,
  so the assertion does not depend on a single-platform shortcut.
- `AGENT fd sample: 0` means the sampled open-fd table did not hold the socket at
  that instant (dockerctl closes idle connections); the socket ownership is
  proven by `GET /api/docker/status` and the builds. The panel's count is zero
  at every sample, which is the invariant this slice needs.

## 4. Why the panel cannot have written the archive

Three independent kinds of evidence, all asserted by the script:

**Filesystem.** The panel and agent have separate roots. Immediately before the
first upload, after every complete, and after every build/load the script
requires:

- `<panel>/state/images` does not exist;
- `<panel>` contains no `*.tar`, `*.tar.gz` or `*.tgz` anywhere;
- every complete path is `<agent>/state/images/inbox/<id>-<name>` and is a
  regular 0600 file of exactly the declared size/hash;
- after build/load the agent has removed its inbox file.

**No credential for a direct call.** The panel has no
`etc/agent/api.token`. The node row is `api_transport=tunnel`. Without the
per-node local-admin token a direct loopback call to `127.0.0.1:<agent-api>`
would answer 401, so the BFF uploads can only have crossed `/agent/tunnel`.
The panel log confirms `agent tunnel connected node=p8i-image-node`.

**Code shape.** The script fails if the checked-out source drifts from these
statements:

| File | Assertion |
|---|---|
| `internal/api/nodes_upload_chunked.go` | the chunk request sets `Body: r.Body` (the browser body is handed to the BFF unread), and there is no `io.ReadAll(r.Body)` |
| `internal/api/nodes_upload_chunked.go` | `agentUploadJSONMax = 64 << 10` bounds the init metadata, not data |
| `internal/modules/docker/http_images_extra.go` | the build/load request is exactly `imageArchiveRequest{Path string}`; no multipart parsing, no `os.Create`/`WriteFile`/`MkdirAll` |
| `internal/modules/docker/images.go` | the path is passed through as `Action: …ImageBuild/ImageLoad, Path: path` |
| `internal/agentcore/docker_images.go` | `inboxFile` rejects any `filepath.Dir(clean) != inbox` path and any hidden `.<id>.part`; the file must be a regular file ≤ 4 GiB; `Load` removes it after use |
| `internal/agentcore/docker_build.go` | `Start` calls `m.images.inboxFile(uploadPath)` and `run` does `defer os.Remove(source)` |

The negative checks in rows 18–20 are the runtime half of the same guard:
`/etc/passwd`, an agent-tree regular file, and the live `.part` file all answer
422 `docker_request_invalid`.

## 5. Cancellation and the >64 MiB context

The same 65 MiB context is used twice. First a session is opened, the first
8 MiB chunk is sent, and the live `.part` file is confirmed at exactly
8 388 608 bytes. `POST /api/docker/images/build` on that `.part` path is 422
(hidden staging names are not buildable). `DELETE` then answers
`cancelled=true bytes_removed=8388608`, the `.part` is gone, and a retry of chunk
0 is `404 upload_not_found`; `complete` is also 404. The second session uploads
all nine chunks, completes with the declared sha256, and builds an image of
136 344 965 bytes. That proves the chunked image path is not bounded by the
64 MiB synchronous upload route.

## 6. Cleanup and current host state

Default run (no `KEEP`):

```text
images before: 3  (saopanel:dev-review, alpine:3.20, busybox:1.36)
images after:  3  (same IDs; no p8i-e2e-* tag)
containers:    0 -> 0
volumes:       0 -> 0
networks:      unchanged
build cache:   pruned (PRUNE_BUILD_CACHE=0 keeps it)
temp roots:    removed with the run's mktemp directory
```

The script removes exactly the image IDs it created (build output, loaded image,
large image, any dangling intermediate) and never runs a broad
`docker image prune`. It compares the complete image/container/volume/network ID
sets before and after and fails if they differ. `KEEP=1` stops the two processes
but keeps the temp roots and test images for inspection.

## 7. Verification suite and remaining

| Command | Result |
|---|---|
| `bash scripts/accept-p8-docker-image.sh` | **PASS**: exit 0, 51 PASS, 0 FAIL, ~29 s |
| `go test ./... -count=1` (umask 022) | **PASS**: exit 0, ~1 m 29 s |
| `go test ./...` under the session's default `umask 077` | **FAIL**: only `internal/paneltls TestBadPrivateKeyPermissionsRejected` (`start error = <nil>`); the test writes a key 0644 but umask 077 makes it 0600. Rerun with `umask 022` (and the single test) passes. This is a test-environment assumption, not a product regression. |
| `go run ./internal/tools/lintarch` | **PASS**: `lint-arch: 0 violation(s)` |
| `bash -n scripts/accept-p8-docker-image.sh` | **PASS** |

Remaining / not covered by this slice:

1. **No `/api/v1/images/build` or `/api/v1/images/load` route.** The build/load
   actions live at `/api/docker/images/build|load`; the task wording maps to
   those. Adding a v1 alias is an API decision, not a bug fix.
2. **Progress `image_id` can be empty** on a successful small build. The image
   exists and `docker image inspect` is authoritative; a retry in
   `imageManager.lookupTag` would make the progress field reliable. No
   production change was made.
3. **Not this slice:** a panel-in-a-container shape, mTLS across real hosts,
   build cancellation (only upload cancellation is exercised), cross-process
   upload resumption, a second read-only panel, and the browser UI walkthrough.
4. The host-agent shape depends on the host's `docker` CLI for `docker build`
   (the agent shells out to it); the acceptance sets `HOME` and `DOCKER_CONFIG`
   into its temp dir because the checkout/HOME can be read-only. A deployment
   with no Docker CLI on PATH fails the build action, not the upload.
