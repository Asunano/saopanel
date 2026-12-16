# P5b 实施证据：panel 客户端 key 仓储 / `pkg/clientjwt` / agent 只读 JWT 门

日期：2026-12-05
基线：`9d4a759` + P4/P5 未提交工作区（`git status` 为 dirty）
阶段：开发阶段，空库/开发库可重置；不读旧数据，不做回填或 in-place 兼容。

范围：plan 17 的 P5b 中**已经落地的一层**——`panel_client_keys` 仓储、`pkg/clientjwt`
的 EdDSA compact token 签发/验证、agent 的 `client_keys.json` 信任表、静态 token 之后的
JWT 回退认证、以及 JWT 客户端的只读方法门。BFF 的签发/解析、panel 侧登记 API/CLI、
`client_keys.json` 发布器、trust 热加载、多 panel E2E 和写客户端均未落地，见 §5。
本文件不声称 P5b 收口，也不声称 P5 收口。

> 本轮只新增本文件与 `docs/evidence/P5a-implementation.md`；未改代码/迁移/前端/其他
> docs，未 `git add`、未 `commit`。

## 1. 目标

P5b 的长期目标是“多读 + 单写”：第二个 panel 用本 panel 的 Ed25519 key 签短时只读 JWT，
agent 按登记的公钥和 scope 验证，写请求在 agent 侧被硬拒绝。本轮交付可独立验证的子集：

1. panel 持久化客户端公钥、scopes、node 范围和启用/吊销状态（不存私钥）。
2. 独立的 `pkg/clientjwt`：`alg=EdDSA`、`aud=agent:<node>`、read-only scope、±60s。
3. agent 读取 `etc/agent/client_keys.json`，按 `kid` 信任一条 key；未知/禁用 key、
   错签名、错节点、过期 token 一律拒绝。
4. JWT 与静态 `local-admin` token 并存：静态优先且保留写能力；JWT 只能读。
5. JWT 身份进入 context 和审计（`client_id`），但不作为写授权。

## 2. 完成清单

| 项 | 状态 | 落点 | 关键结果 |
|---|---|---|---|
| `panel_client_keys` 仓储 | 完成（仅仓储） | `internal/core/nodehub/clientkeys.go:77`、`:206`、`:229`、`:257` | create/list/get/resolve/disable/revoke；公钥 32 字节 raw base64url；scope 只允许 read；node_ids 空=全部节点 |
| JWT 库 | 完成 | `pkg/clientjwt/clientjwt.go:95`、`:100`、`:138`、`:175`、`:189` | compact EdDSA；claims 全集；签名/alg/claims/aud/node/时间/scope 校验；scope 交集 |
| agent 信任表 | 完成（只读、非热加载） | `internal/agentcore/clienttrust.go:75`、`:92`、`:156` | 加载 `client_keys.json`；缺省/空/畸形只关闭 JWT；条目全有或全无；kid/client_id/enabled/node_ids/scope 检查 |
| agent JWT 认证 | 完成 | `internal/agentcore/api_auth.go:123`、`internal/agentcore/api_server.go:149` | 静态 token 先比较；恰好两段的 JWT 才回退；失败统一 401 `token_invalid` |
| 只读方法门 | 完成（方法级） | `internal/agentcore/api_server.go:261` | JWT 只允许 GET/HEAD/OPTIONS；其他方法 403 `scope_denied` + `details.reason=read_only_client` |
| JWT 身份/审计 | 完成 | `internal/agentcore/clienttrust.go:188`、`internal/agentcore/api_request_audit.go:120`、`api_audit.go:54` | `client_id`/`sub`/`scopes` 入 context；request/action 审计行写 `client_id` |
| agent 接线 | 完成（默认路径） | `cmd/agent/api.go:39`、`internal/agentcore/clienttrust.go:77` | `ClientKeysFile` 未设置时用 `paths.AgentDir()/client_keys.json`，在 `paths.SetRoot` 之后解析 |

## 3. API / 行为

### 3.1 `panel_client_keys` 仓储

表在 `migrations/0041_nodes.sql:95`：

```sql
panel_client_keys(
  client_id PRIMARY KEY, name, kind, kid, public_key,
  scopes_json, node_ids_json, enabled, key_epoch, created_at, revoked_at, last_used_at
)
```

| 方法 | 语义 |
|---|---|
| `CreateClientKey(ctx, in)` | 事务内生成/校验 `client_id`、`kid`；`client_id` 为空生成 `pc_` + 43 字符；`kid` 为空生成 `pk_` + 公钥 SHA-256 前 16 hex；public_key 必须是 32 字节 raw，以 unpadded base64url 存；`kind` 缺省 `panel`，允许 `panel|app|cli`；`enabled` 缺省 true；`key_epoch=1` |
| `ListClientKeys` | 按 `created_at DESC, client_id` |
| `GetClientKey` | 按 `client_id`；不存在 `ErrNotFound` |
| `ResolveClientKey` | 按 `kid`；`enabled=0` 或 `revoked_at` 非空时返回 `ErrNotFound`（对调用方等价于未知 key） |
| `SetEnabled` | 改 `enabled`；已吊销行返回 `ErrConflict`；未知 `ErrNotFound` |
| `RevokeClientKey` | 首次写 `revoked_at` + `enabled=0`；重复吊销保留第一次时间戳；未知 `ErrNotFound` |

约束：

- `normalizeClientKeyScopes` 只接受 `*:read` 和列出的 `<domain>:read`（含
  `inventory/sites/apps/databases/cron/files/logs/services/containers/redis/security/
  jobs/events/audit`），拒绝 `sites:write`、`*:write`、`local-admin`、`terminal`、
  `bogus:read`；至少一个 scope。
- `node_ids_json=[]` 表示全部节点；非空时每个 id 走 `protocol.NormalizeNodeID`。
- 表没有 `kid` 唯一索引，`CreateClientKey` 自己用 `clientKeyTaken` 在事务内检查
  `kid` 和 `client_id` 冲突（`ErrConflict`）。
- `last_used_at` 会被读入 `ClientKey`，但仓储没有更新方法；本轮没有任何路径写它。
- 仓储不接触私钥；只有公钥、scope 和 node 范围。

### 3.2 `pkg/clientjwt`

与 `pkg/approvaltoken` 分离：approval token 绑定一次写调用的字节，client JWT 认证
一个客户端；两套 claims/验证器互不接受。

**Claims**（`clientjwt.go:59`）：

```text
iss, aud=agent:<node_id>, sub, client_id, role, scopes[],
node_id, iat, exp, nbf?, jti, client_version?
```

- `role` 只用于审计，不授权；agent 侧固定把身份 `Role` 写成 `reader`，不信 claim。
- `sub`、`jti`、`iss`、`aud`、`client_id`、`role`、`node_id` 必填；`exp`、`iat` 必填；
  `scopes` 非空且每一项必须是 read scope。
- `HasReadScope` 只接受 `*:read` 或 `<domain>:read`；带 `:` 的 domain、空白、写 scope、
  `local-admin`、`terminal` 都不接受。
- `IntersectScopes(a,b)` 返回交集：`*:read` 覆盖另一侧的 read scope，结果去重且保序。

**签发/验证**：

- `Sign(priv, claims)` / `SignWithKID(priv, kid, claims)`：header
  `{"alg":"EdDSA","typ":"JWT","kid":...}`，三段 unpadded base64url，签名覆盖前两段。
- `KeyID(token)` 只读 header；在 `Verify` 成功前不可信。
- `Verify(pub, token, opts)` 顺序固定：key/options → 三段 → alg 必须是 `EdDSA` →
  签名 → payload → 必填 claims → `aud` 与 `node_id` 同时匹配 opts → `iat/exp/nbf`
  ±60s → scope。失败不返回 claims。
- `VerifyOptions` 要求 `Audience` 和 `NodeID` 都非空且满足
  `Audience == "agent:"+NodeID`；空值不能静默关闭节点绑定。
- `RequiredScope` 非空时必须是 read scope，且 token scopes 必须覆盖它。
- `exp` 超过 `now+60s` 才拒绝；`iat`/`nbf` 超前超过 60s 拒绝；`nbf` 可省略。

### 3.3 agent `client_keys.json`

- 默认路径 `paths.AgentDir()/client_keys.json`；`cmd/agent/api.go` 没有覆盖
  `ClientKeysFile`，所以生产走默认路径，`paths.SetRoot(dataDir)` 之后解析。
- 文件是一个 JSON 数组；每条：

  ```json
  {
    "kid": "pk_...",
    "client_id": "pc_...",
    "public_key": "<32-byte Ed25519 raw, unpadded base64url>",
    "scopes": ["*:read"],
    "node_ids": ["node-a"],
    "enabled": true
  }
  ```

- 加载是**全有或全无**：文件不存在、为空数组、JSON 畸形、任意一条 `kid`/`client_id`
  为空、公钥不是 32 字节、或重复 `kid`，都会让整张信任表为空，JWT 全部关闭；静态 token
  仍然工作，启动不失败。
- `enabled` 必须显式为 true 才信任；缺省 false。
- `node_ids=[]` 表示所有节点；非空时目标 node 必须在列表中。
- 信任表在 `NewAPIServer` 构造时一次加载（`api_server.go:149`），之后不再读文件；
  测试 `TestClientKeysDefaultPath` 覆盖默认路径。
- 代码只读文件，不 `stat` 检查 0600；部署/安装器需要保证 0600，公钥本身不是秘密。

### 3.4 认证优先级与错误映射

`apiAuth.authenticate`：

1. 没有 `Authorization: Bearer ...` → 401 `unauthenticated`。
2. 静态 token 常量时间比较，命中即 `local-admin`（`Auth=static`，scope
   `local-admin`），保留全部写能力。
3. 否则，只有值恰好包含两个 `.` 时才尝试 JWT；`trust.Verify(token, nodeID)` 成功则
   返回 `APIIdentity{Auth:"jwt", ClientID, Sub, Role:"reader", Scopes:交集}`。
4. 所有 JWT 失败（未知 kid、禁用、node 范围不符、错签名、过期、错 aud/node、
   `local-admin` scope、无交集 scope）都落到同一个 401 `token_invalid`，响应不区分原因。

因此 plan 里的 401 `unknown_issuer`、403 `node_mismatch`/`scope_denied`（针对
`local-admin` JWT）这些**可区分错误码没有实现**：当前统一 401，避免向调用方泄露
“kid 是否存在/节点是否匹配”。`TestClientJWTRejections` 固定了这一点。

### 3.5 只读方法门

认证之后、路由之前：

```go
if ident.Auth == "jwt" {
    switch r.Method {
    case GET, HEAD, OPTIONS:
    default:
        403 scope_denied, details.reason = "read_only_client"
    }
}
```

- 该门只作用于 `Auth == "jwt"`；静态 `local-admin` 不经过它，P4 写路径回归仍通过
  （`TestClientJWTReadOnly` 用静态 token POST 得 200）。
- 所有非安全方法在进入 handler 前被拒：写端点、job 提交、terminal ticket、审批消费
  都不会执行；请求体也不会被解析。
- 门是**方法级**，不是 plan 的“路由 → 所需 scope”表：任何 GET/HEAD 对 JWT 都放行
  （包括下载/导出/SSE），没有 per-domain scope 检查；一个 `*:read` JWT 实际拥有全部
  读端点。
- 反向限制也存在：`clientTrust.Verify` 把 `RequiredScope` 固定为 `*:read`，所以只带
  `sites:read` 这类具体 scope 的 JWT 不能通过认证；只有包含 `*:read` 的 token 可用。
  这与“按登记 scope 降权”的目标只完成了一半（交集逻辑在，但入口要求通配读）。

### 3.6 审计

- `APIIdentityFromContext` 暴露 `client_id`/`sub`/`scopes`/`auth`。
- request 审计行和 action 审计行都用 identity 的 `sub` 作为 actor、`client_id` 写入
  detail/列；静态 token 回退为 `local`/`local`。
- 本轮没有 panel 侧 `client_key.*` 审计，因为登记 API/CLI 未实现。

## 4. 测试证据

### 4.1 目标包（本轮复核）

```bash
export PATH="$PWD/.toolchain/go/bin:$PATH"
export GOPATH=/root/gopath GOMODCACHE=/root/gopath/pkg/mod GOCACHE=<workspace 临时目录>

go test ./internal/core/nodehub ./pkg/clientjwt -count=1
# ok saopanel/internal/core/nodehub 3.248s
# ok saopanel/pkg/clientjwt 0.014s

go test ./internal/agentcore -count=1
# ok saopanel/internal/agentcore 20.248s
```

- 仓储：`TestCreateClientKeyDefaultsAndRow`（默认 kid/kind/enabled/epoch、base64url 行）、
  `TestCreateClientKeyRejectsInvalidFields`（短/长公钥、坏 kind、无/空/写/local-admin/
  terminal/未知 domain scope、坏 node id）、`TestCreateClientKeyConflicts`（重复 kid/
  client_id）、`TestListGetAndResolveClientKey`、`TestSetEnabledClientKey`、
  `TestRevokeClientKey`（吊销终态、重复保留时间戳、禁用→`ErrConflict`）。
- JWT 库：`TestSignVerifyRoundTrip`、`TestSignWithCustomKID`、
  `TestVerifyRejectsMalformedTokens`、`TestVerifyRejectsWrongAlgorithm`、
  `TestVerifyTimeWindow`、`TestVerifyAudienceAndNode`、`TestVerifyScopes`、
  `TestVerifyRejectsBadSignatures`、`TestVerifyRejectsMissingClaims`、
  `TestIntersectScopes`、`TestHasReadScope`。
- agent 信任/门：`TestClientJWTReadOnly`（合法 JWT GET 200，同 token POST 403
  `scope_denied`，静态 token POST 200，identity 字段正确）、`TestClientJWTRejections`
  （wrong_node/wrong_signature/expired/node_ids_mismatch/disabled/unknown_kid 全部
  401 `token_invalid`）、`TestClientKeysMissingEmptyOrMalformedKeepsStatic`、
  `TestClientKeysDefaultPath`。

### 4.2 E2E

**未执行多 panel E2E。** 本轮没有 BFF 的 JWT 铸造/解析，也没有 panel 侧登记/发布
`client_keys.json` 的 API 或 CLI；第二 panel 进程无法真正拿到并出示 JWT。现有测试是
agent 进程内的 `httptest` 跨层验证（trust 文件 → `apiAuth` → 只读门），不是双 panel
进程、双 data dir、同一 agent 的 E2E。`scripts/accept-p5-readonly.sh` 未创建，
`docs/evidence/P5-readonly.md` 不存在。

### 4.3 其他

- 前端：`npm run typecheck`、`npm run build` 通过；本轮没有前端只读横幅/按钮改动，
  所以这只是构建基线，不是 P5b UI 验收。
- 全量 Go：lead 提供的本轮结果为通过。本报告在 root 沙箱额外复跑 `go test ./...` 时，
  `internal/paneltls/TestBadPrivateKeyPermissionsRejected` 出现 1 个失败
  （`start error = <nil>, want permission rejection`）；该包不在 P5b 改动范围，未作为
  P5b 回归处理，但 P5b 收口前应单独复核，不能据本报告宣称全量全绿。

## 5. 偏差与未做

| 项 | 现状 | 影响 / 后续 |
|---|---|---|
| BFF 签发/解析 | 未实现。没有 `internal/bff/credential.go`、resolver、按 node 现签 5min JWT；`agentclient` 仍用单一路径 token | 第二 panel 无法通过 BFF 访问 agent；P5b 的“多读”没有端到端路径 |
| panel 登记 API/CLI/发布器 | 未实现。没有 `internal/api/client_keys.go`、`cmd/saopanel/client_key.go`，没有把公钥写进目标 agent `client_keys.json` 的 writer | 只能手工把公钥文件复制到 agent；`client_id`/审计/禁用流程不存在 |
| agent trust 热加载 | 未实现。信任表在 `NewAPIServer` 一次加载，SIGHUP/mtime 都不重载 | 轮换/禁用 key 需要重启 agent；panel 侧 `disabled/revoked` 不会自动反映 |
| 多 panel E2E | 未执行 | 不能声称 A 写/B 读/B 写 403；§4.2 已明确 |
| 写客户端 | 未实现。没有“第二个写客户端”注册、`write_clients=1` 的执行点或 client 级互斥；本轮只做只读 JWT | 单写仍只是 capabilities 里的一个数字，不是强制 |
| capabilities 真实值 | 未更新。`api_capabilities.go:63-72` 仍是 `algorithms=[]`、`max_clients=1`、`write_clients=1`、`multi_client=false`；`agentapi.ClientPolicy` 也没有 `read_clients_max` 字段 | 客户端从 capabilities 读不到 EdDSA/多客户端能力，不能靠文档猜；P5b-2 的 caps 验收未做 |
| 只读门分类 | 方法级而非路由 scope 表；GET 下载/导出/SSE 一律放行，GET 触发的隐式 job 没有单独标记；no table default-deny | 若未来有“GET 但写”的端点会绕过；plan 的 scope 表/`/whoami` 未做 |
| scope 语义 | 入口要求 `*:read`；只有具体 `sites:read` 的 JWT 认证失败；认证后也不按 scope 限制具体域 | 不能签发最小权限读客户端；scope 交集只做了“至少一个”的粗校验 |
| 错误码 | 所有 JWT 失败统一 401 `token_invalid`，包括未知 issuer/kid、node mismatch、JWT 带 `local-admin` | 与 plan 的 `unknown_issuer`/`node_mismatch`/`scope_denied` 不一致；调用方无法区分，排障只能看 agent 日志 |
| issuer 校验 | 没有 issuer allowlist；claims 要求 `iss` 非空，但任意 `iss` 只要 key 可信就通过 | 多 panel 时无法按 issuer 区分；目前靠 `kid` + `client_id` 绑定 |
| `client_keys.json` 模式 | 代码只读，不 stat 0600；测试写入 0600 | 公钥不是秘密，但 plan 的 0600 要求依赖部署保证，不是代码强制 |
| `last_used_at` | 字段存在、读取存在，没有更新路径 | 无法审计 key 最近使用；plan 的 last_used 未落地 |
| 只读 UI / node 只读门 | 未实现 `internal/api/nodes_readonly.go`、只读横幅、禁用写按钮、显式 node 上下文 | `legacy_dual_source|migrating` 的 panel 写仍可能发生；P5b-5 未做 |
| `client_key.*` 审计 | 没有登记/禁用/吊销 API，因此没有审计事件 | 无法证明 key 生命周期 |
| 同机 OS 权限 | 第二 panel 若同用户运行，可读宿主 `api.token`（已知残余风险） | P5b/P6 必须单列；跨主机只读未验证 |

## 6. 下一步

1. **P5b-3**：`internal/api/client_keys.go` + `cmd/saopanel/client_key.go`，实现登记、
   禁用、吊销、fingerprint，以及把本 panel 公钥写入目标 agent `client_keys.json`
   的 root-only 发布器；补 `client_key.*` 审计。
2. **P5b-4**：BFF credential resolver——宿主 static、非宿主现签只读 JWT、
   revoked/retired fail closed、空 `api_token_file` 不回退默认路径。
3. **P5b-2 收口**：把方法门升级为路由 → scope 表；更新 capabilities 为
   `algorithms=["EdDSA"]`、`multi_client=true`、`read_clients_max`；补 `/v1/whoami`；
   明确 `*:read` 与具体 read scope 的入口策略。
4. **P5b-1 收口**：trust 热加载（SIGHUP/mtime）与 key 禁用即时生效；文件模式校验；
   `last_used_at` 更新；统一或文档化错误码。
5. **P5b-5/6**：panel 侧只读门 + 前端横幅/禁用写；写 `scripts/accept-p5-readonly.sh`，
   用两个独立 data dir 的 panel 接同一 agent，验证 A 写 200 / B 读 200 / B 写 403 /
   B job/terminal 403 / 审计含 `client_id`。


## 2026-12-06 client_keys 热加载

- `clientTrust.refresh()` 在每次 JWT 校验前比较文件 mtime/size；
- 变更时重新读取/校验 `client_keys.json`，无需 agent 重启；
- 文件删除/清空会立即禁用 JWT，static token 不受影响；
- `Verify` 使用 RLock 读取 key map，修掉 len(map) 的竞态。
- `go test ./internal/agentcore -run ClientJWT -race` 通过。

## 2026-12-06 client key trust deploy interface

- agent `GET /v1/client-keys` / `PUT /v1/client-keys`：仅 static local-admin。
- `PUT` 校验整个数组、原子写 0600、热生效；非法项整批拒绝。
- 为未来远端 panel/transport 保留同一接口；当前仍 loopback。
- 单测 `TestClientTrustReplaceHotReload`。
- 最终镜像 `saopanel:formal-latest` = `c7ab671c20d8`（12:08Z），cutover 8/8。

## 2026-12-06 node-scoped client key deploy

- panel BFF `GET/PUT /api/nodes/{id}/v1/client-keys`，admin-only。
- 代理到 agent `GET/PUT /v1/client-keys`，为多节点 transport 预留同一形状。
- 测试 `TestAgentClientKeysNodeWrite`。
- 最终镜像 `saopanel:formal-latest` = `6be98f322d86`（12:14Z），cutover 8/8。

## 2026-12-06 panel client key sync

- panel `POST /api/nodes/{id}/client-keys/sync`：从 `panel_client_keys` 读取 enabled/未吊销记录，
  PUT 到 agent `/v1/client-keys`。
- 测试 `TestClientKeysSyncPushesTrustCopy`。
- 最终镜像 `saopanel:formal-latest` = `b88bc68a1a86`（12:20Z），cutover 8/8。
