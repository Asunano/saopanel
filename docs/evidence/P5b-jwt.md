# P5b 验收证据：agent `client_keys.json` + 只读 JWT

日期：2026-12-05（UTC）
基线：`9d4a759` + P5 未提交工作区（`git status` dirty）
命令：`bash scripts/accept-p5b-jwt.sh`
环境：x86_64、Docker 29.10.1、`.toolchain/go` 1.23.12
结果：**通过**。脚本连续运行 4 次均通过；每次重建 volume、panel 密钥和 JWT。
本文引用最后一次完整输出，另外两次的断言集合与状态码相同。

> 本轮只新增 `scripts/accept-p5b-jwt.sh` 与本文；未修改代码、Docker 源或迁移，
> 未 `git add`、未 `commit`。

## 1. 验收目标

验证 P5b 的 agent 侧信任锚与只读门：

1. panel 的 `state/secrets/panel_ed25519.key` 私钥 seed 能签出 agent 接受的
   compact EdDSA client JWT；
2. 由同一 seed 派生的公钥写入 agent 默认信任路径
   `<data_dir>/etc/agent/client_keys.json`（0600），`kid` 使用 `clientjwt` 的派生值
   （`pk_` + SHA-256(pub) 前 16 hex）；
3. agent 启动时加载该文件后，**只带 JWT、不带静态 token** 的请求可以读；
4. JWT 的写方法在路由前被硬拒绝（403 `scope_denied` / `read_only_client`），
   不会到达 Redis；
5. 错 `aud`、过期 JWT 统一 401 `token_invalid`；
6. 静态 `api.token` 仍保留 break-glass 写路径（非 403）；
7. 证据不含私钥或 JWT 明文，只保留 prefix、SHA-256 和 claims 摘要。

## 2. 运行形状

- 起始镜像 `saopanel:formal-latest`，ID
  `1dbb243d579a83dd860bc2b96169cf352eccd012cc4f269a5eaad8c5723ffd59`；
  临时镜像 `saopanel:p5b-jwt` 由当前工作区编译的 `saopanel`、`saopanel-agent`
  和临时 `p5b-jwt-helper` 叠加而成，ID
  `8249de00be3c47c4774a9a68c1c08a0c99c35e1b0caa115af1ca1064b6089467`。
  构建前后 `formal-latest` 的 ID 未变化。
- panel 容器 `p5b-jwt`：`-p 18100:8080`、`SAOPANEL_ENTRANCE=off`、
  `SAOPANEL_AGENT=off`、volume `p5b-jwt-root:/opt/saopanel`；`/healthz`、
  `/api/auth/setup`、`/api/auth/login` 均通过。
- agent 独立数据目录 `/opt/agent-jwt`，`agent.yaml` 指定
  `server=ws://127.0.0.1:8080/agent`、API `127.0.0.1:7444`。节点凭据使用 panel
  全局 `state/node.token` 的 0600 副本，未改 panel 文件。
- JWT 签名在容器内由临时 Go helper 完成；helper `import saopanel/pkg/clientjwt`，
  seed 不离开容器。token 写入 0600 文件后，由 `curl -H @header_file` 读取，
  token 不出现在 argv。
- 所有 agent API 调用都在容器内对 `127.0.0.1:7444` 执行；临时镜像额外安装了
  `curl`（`apk add --no-cache curl`）。

## 3. 证据

### 3.1 panel 节点凭据与签名密钥

```text
PASS panel global node token: prefix=315d7016c3e3 sha256=526d9f9348149cc5aafbca7a656f9c1d514835dc7e172936ff023ac04c54b303 mode=600 saopanel:saopanel
PASS panel approval key: sha256=7e56a91018302f0b75e92d0823f18f71723574874e1b00053fcd4ab6e48801c8 mode=600 saopanel:saopanel (seed never printed)
PASS agent node credential = panel /opt/saopanel/state/node.token: sha256=526d9f9348149cc5aafbca7a656f9c1d514835dc7e172936ff023ac04c54b303 mode=600 root:root
PASS persisted agent.id=p5b-jwt-node (mode 600 root:root)
```

- 全局 token 的前缀/SHA-256 与 agent 副本一致，证明使用的就是 panel 的
  `state/node.token`。
- 私钥文件只记录 mode 与 SHA-256；seed、base64 内容和完整 token 均未输出。

### 3.2 JWT claims 与签名材料

`clientjwt.Sign` 使用默认派生 kid。实际 claims：

```json
{"iss":"saopanel","aud":"agent:p5b-jwt-node","sub":"pc_test","client_id":"pc_test","role":"reader","scopes":["*:read"],"node_id":"p5b-jwt-node","iat":1796504407,"exp":1796504737,"jti":"jti_30aa3002441af894b4292b977e1ecf92"}
```

```text
PASS signed client JWT: kid=pk_965011662734aede client_id=pc_test aud=agent:p5b-jwt-node scopes=[*:read] exp=2026-12-05T21:05:37Z
PASS JWT evidence: prefix=eyJhbGciOiJF length=460 sha256=12d624ded02c6107be6f03733aac99e937b4c7cd890ea718fe446a1fbbcfc4fa public_key_sha256=965011662734aede94b9c33413da01e2744f1702ae602d06f7a1f5ea29886970 (plaintext withheld)
```

- `iat=1796504407`（2026-12-05T21:00:07Z），`exp=1796504737`
  （2026-12-05T21:05:37Z），窗口 5m30s（签发时 `iat=now-30s`、`exp=now+5m`）。
- `kid` 与公钥 SHA-256 前 16 hex 一致：
  `965011662734aede...`。
- JWT 长度 460，只记录前 12 字符和整体 SHA-256；完整 token 未进入证据。

### 3.3 `client_keys.json`

```text
PASS client_keys.json: kid=pk_965011662734aede mode=600 root:root sha256=92ee9183583578b039c380fb4e8141165a7e6a316ff1539cc36988a31b370ae0 (public half only)
```

脚本对文件内容做的断言：

- 恰好 1 条记录；
- `kid` 等于已签 token 的 kid；
- `client_id="pc_test"`；
- `scopes=["*:read"]`；
- `node_ids=["p5b-jwt-node"]`；
- `enabled=true`；
- `public_key` 非空且为 32 字节 raw Ed25519 的 base64url（由 helper 用
  `base64.RawURLEncoding` 写入）；
- 文件内不含 `PRIVATE`/`private_key`/`seed` 字样；
- mode 0600。

路径是 agent 的默认信任路径
`/opt/agent-jwt/etc/agent/client_keys.json`（`paths.AgentDir()`），因此没有使用
`ClientKeysFile` 覆盖。

### 3.4 agent 上线

```text
PASS GET /api/nodes: id=p5b-jwt-node status=online lifecycle=active mode=legacy_dual_source agent_version=dev
PASS agent id read back from /opt/agent-jwt/etc/agent/agent.id: p5b-jwt-node (global node credential accepted)
PASS agent log: time=2026-12-05T21:00:38.663Z level=INFO msg="agent HTTP API listening" addr=127.0.0.1:7444 token_file=/opt/agent-jwt/etc/agent/api.token
PASS panel log: time=2026-12-05T21:00:38.667Z level=INFO msg="agent connected" node=p5b-jwt-node name=c23f7ed7ab6e version=dev remote=127.0.0.1:33764
```

`agent_version=dev` 是因为构建只带 `-s -w`，未注入发布版本；不影响本验收。
`mode=legacy_dual_source` 是全局 `state/node.token` 连接方式在 `nodes` 表中的既有
形态。节点在 agent 启动前已写入 `agent.id`，因此 JWT 的 `aud/node_id` 可以在
`client_keys.json` 加载前确定。

### 3.5 agent API 矩阵

所有请求都在容器内 `curl 127.0.0.1:7444`；JWT 请求的 header 文件只含
`Authorization: Bearer <jwt>`，没有静态 token。

| # | 请求 | 凭据 | 状态 | 响应摘要 | request_id |
|---|---|---|---|---|---|
| 1 | `GET /v1/capabilities` | valid JWT | **200** | `data.node_id=p5b-jwt-node`、`api_version=v1` | `req_b7e5099219500faa` |
| 2 | `POST /v1/redis/keys/x` | valid JWT | **403** | `error.code=scope_denied`、`details.reason=read_only_client`、`message=read-only client` | `req_ac488dc5d7456031` |
| 3 | `GET /v1/capabilities` | wrong `aud` | **401** | `error.code=token_invalid` | `req_927f6c203f82a007` |
| 4 | `GET /v1/capabilities` | expired JWT | **401** | `error.code=token_invalid` | `req_b1570482a77e5950` |
| 5 | `GET /v1/capabilities` | static `api.token` | **200** | 静态凭据仍有效 | — |
| 6 | `POST /v1/redis/keys/x` | static `api.token` | **405** | `error.code=method_not_allowed`（**非 403**） | `req_0da3ef2478d26ec5` |

关键判定：

- 第 1 条证明 JWT 单独通过认证并进入读路由；同一 agent 的 `client_keys.json`
  在启动时被成功加载（agent 日志没有 `client_keys.json` 警告）。
- 第 2 条证明写方法在认证后、路由前被拒；`read_only_client` 是
  `api_server.go` 的 JWT 方法门，Redis 后端没有被调用。
- 第 3/4 条证明错 audience 与过期 token 都落到统一的 401 `token_invalid`，不泄露
  具体失败原因。
- 第 6 条是静态 token 的回归：`POST` 已经进入路由并得到 405，排除了“静态 token
  也被 403 只读门拦住”的情况，说明 break-glass 写路径仍然可达。

### 3.6 重跑与清理

脚本使用固定名称 `p5b-jwt` / `p5b-jwt-root` / `saopanel:p5b-jwt`，启动前先删除
残留，`EXIT` trap 删除容器、volume、临时镜像和临时目录；`KEEP=1` 可保留现场。
连续 4 次执行均以：

```text
PASS P5b client_keys.json + read-only JWT acceptance passed
```

结束。每次重新生成 panel 密钥、node token、JWT 和 `client_keys.json`，因此
kid/SHA-256 每次不同，但状态码与错误码一致。

四次运行均无失败断言；`KEEP=0` 退出后 `docker ps -a`、`docker volume ls`、
`docker images` 中均无 `p5b-jwt` / `p5b-jwt-root` / `saopanel:p5b-jwt` 残留。
失败时 trap 会输出 panel 与 agent 日志尾部，便于定位；本次没有需要记录的失败。

## 4. 判定

| 验收项 | 结果 | 证据 |
|---|---|---|
| 当前树二进制 + `saopanel:formal-latest` 临时镜像 | 通过 | 镜像 ID、base ID 未变 |
| panel health/setup/login | 通过 | `/healthz`、setup、login |
| agent 使用全局 `state/node.token` 上线 | 通过 | `online/active`、token SHA-256 一致 |
| `client_keys.json` 默认路径、0600、派生 kid | 通过 | mode/hash、kid 断言 |
| JWT GET 读 | 通过 | 200 `capabilities` |
| JWT POST 写被拒 | 通过 | 403 `scope_denied`/`read_only_client` |
| 错 aud / 过期 | 通过 | 401 `token_invalid` |
| 静态 token 写路径 | 通过 | 405，非 403 |
| 证据不泄露私钥/JWT 明文 | 通过 | 仅 prefix、SHA-256、claims |

## 5. 范围与已知边界

- 本验收只覆盖 **agent 侧信任表 + JWT 认证/只读门**。panel 侧的
  `panel_client_keys` 登记 API/CLI、BFF 自动签发、`client_keys.json` 发布器和
  trust 热加载不在本轮脚本内；`client_keys.json` 是在 agent 启动前手工写入的，
  与当前实现的“启动时一次加载”一致。
- `GET /v1/capabilities` 返回 `auth.algorithms=[]` 仍是 P5b 实现记录中的已知缺口，
  本脚本只验证该端点对 JWT 返回 200，不声称 capabilities 已宣传 EdDSA 客户端。
- JWT 只读门是方法级（GET/HEAD/OPTIONS 放行），不是按 domain 的 scope 表；
  本脚本固定验证 `*:read` 的粗粒度行为。
- 临时镜像需要网络执行 `apk add curl`；无网络环境会在此步失败并保留诊断日志。

---

## 2026-12-05 capabilities 更新

`GET /v1/capabilities` 不再把 JWT 隐藏：
- `auth.algorithms = ["ed25519"]`（approval + 只读 client JWT 同一签名族）
- `auth.static_token = true`（本机 break-glass）
- `clients = {max_clients:3, write_clients:1, multi_client:true}`

E2E 中 “algorithms 为空” 的旧观察已关闭。
