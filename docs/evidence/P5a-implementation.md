# P5a 实施证据：enrollment / `nct_` 凭据 / `/agent` 三路 / Welcome / agent 重连

日期：2026-12-05
基线：`9d4a759` + P4/P5 未提交工作区（`git status` 为 dirty）
阶段：开发阶段，空库/开发库可重置；不读旧数据，不做回填或 in-place 兼容。

范围：plan 17 的 P5a 中**已经落地的一层**——`enr_`/`nct_` 仓储、节点身份管理端点、
`/agent` 三路预认证与 Hello 后绑定、Welcome 一次性签发 `nct_`、agent 原子落盘与重连、
enrollment 成功后节点转为 `native`。本文件不覆盖 P5a-4 的在线轮换帧、P5a-5 的 BFF
per-node 凭据与 `api.token` 轮换、P5a-6 的安装器 enrollment、P5a-7 的全局 token 退役；
这些在 §5 单列。本文件不声称 P5a 收口，也不声称 P5 收口。

> 本轮只新增本文件与 `docs/evidence/P5b-implementation.md`；未改代码/迁移/前端/其他
> docs，未 `git add`、未 `commit`。

## 1. 目标

P5a 的长期目标是“每节点一份链路凭据，enrollment 一次性，全局 token 退役”。本轮交付的
可独立验证子集是：

1. panel 持久化一次性 `enr_` token 和逐节点 `nct_` 凭据（只存 SHA-256，明文只返回一次）。
2. 管理员端点完成 enroll / rotate / revoke / retire，并保持 panel 行与 audit 一致。
3. `/agent` 同时接受 `enr_`、`nct_` 和旧 panel 全局 token；前两者必须在 upgrade 后按
   `Hello.NodeID` 绑定，未认证请求不 upgrade。
4. `enr_` 首次连接成功后，Welcome 携带新 `nct_`；agent 原子替换 token 文件，并用它重连。
5. enrollment 成功的节点写 `mode=native`，不再默认落 `legacy_dual_source`。

## 2. 完成清单

| 项 | 状态 | 落点 | 关键结果 |
|---|---|---|---|
| enrollment 仓储 | 完成 | `internal/core/nodehub/enroll.go:72`、`:161`、`:215` | `ne_` id + `enr_` 47 字符；只存 SHA-256；TTL；单次消费用条件 UPDATE |
| credential 仓储 | 完成 | `internal/core/nodehub/credential.go:40`、`:110`、`:159` | 每节点 epoch `max+1`；current + retiring 60s；哈希常量时间比较；吊销全部 generation |
| 节点投影/生命周期 | 完成 | `internal/core/nodehub/registry_credential.go:174`、`:186`、`:224` | `EnrollNode` / `RotateNodeCredential` / `RevokeNode`；`SetNodeCredential`、`MarkNodeStatus`、`SetNodeMode` 写库并刷新缓存 |
| panel API：enroll/rotate/revoke | 完成 | `internal/api/nodes_enroll.go:77`、`:90`、`:140`、`:178` | 201/200/204；`Cache-Control: no-store`；admin + CSRF；token 只进响应体 |
| panel API：retire | 完成（软退休） | `internal/api/nodes.go:136` | `DELETE /api/nodes/{id}?confirm=<id>` 204；home 拒绝；行保留，agent 数据不动 |
| `/agent` 三路认证 | 完成（legacy 未加窗口） | `internal/core/nodehub/ws.go:266`、`:121`、`:322` | 先按 token 形状预认证，upgrade 后再校验 hash/绑定/消费；失败 close 4401 |
| Welcome 一次性 `nct_` | 完成 | `internal/core/nodehub/ws.go:139`、`:96` | 仅 enrollment 路径签发；`nct_` 重连不再签发（Welcome.Credential 为空） |
| agent 原子持久化/重连 | 完成（token 文件） | `internal/agentcore/link.go:61`、`:104`、`:124` | 0600、父目录 0700、临时文件 + fsync + rename；下一次 dial 使用新 `nct_` |
| enrollment native mode | 完成 | `internal/core/nodehub/ws.go:150` | enrollment 成功后 `SetNodeMode(..., "native")`；测试断言 `rec.Mode == "native"` |

## 3. API / 行为

### 3.1 token 格式、存储与投影

| 秘密 | 形状 | 持久化 | 展示 |
|---|---|---|---|
| enrollment | `enr_` + 32 字节 base64url = 47 字符 | `node_enrollments.token_hash`（SHA-256 hex，唯一） | `token_prefix` = `enr_` + 前 8 字符 |
| node credential | `nct_` + 32 字节 base64url = 47 字符 | `node_credentials.credential_hash`（SHA-256 hex，唯一） | `nodes.credential_prefix` / `credential_epoch` |
| enrollment id | `ne_` + 16 字节 hex | `node_enrollments.id` 主键 | 响应 `enrollment_id` |

- 明文只在签发响应里出现一次；仓储层不返回 hash（`Credential.Hash` 带 `json:"-"`）。
- 审计只写 `enrollment_id`、`node_id`、`prefix`、`epoch`、`expires_at`、`ttl_seconds`，
  测试对每个事件序列化后断言不包含 token 明文。
- `node_credentials` 主键 `(node_id, epoch)`；`credential_hash` 全局唯一；`nodes` 的
  `credential_hash` 只存当前投影。

### 3.2 仓储 API 与语义

**enrollment**

| 方法 | 语义 |
|---|---|
| `CreateEnrollment(ctx, nodeID, name, labels, createdBy, ttl)` | 校验/规范化 `node_id`；生成 token 和 `ne_`；`ttl<=0` 时仓储默认 20m；只写 `node_enrollments`，不写 `nodes` |
| `GetEnrollment` / `ListEnrollments` | 按 `ne_` / 全量读取；不返回 hash |
| `ConsumeEnrollment(ctx, token, nodeID, ip)` | 一个事务：按 hash 查行 → 检查 revoked/used/expired/mismatch → `UPDATE ... WHERE used_at IS NULL AND revoked_at IS NULL` → 行数 0 视为 `ErrUsed`。node 不匹配不消费，token 可修正后重试 |
| `RevokeEnrollment` | 只吊销未使用 token；已消费返回 `ErrUsed`；重复吊销幂等 |

错误：`ErrNotFound`（未知/格式不符）、`ErrUsed`、`ErrExpired`、`ErrNodeMismatch`、
`ErrRevoked`。

**credential**

| 方法 | 语义 |
|---|---|
| `IssueCredential` / `RotateCredential` | 事务内 `MAX(epoch)+1`；把该节点原 `current` 改为 `retiring` 且 `not_after=now+60s`；插入新 `current`。返回新明文与 `prefix` |
| `CurrentCredential(nodeID)` | 读当前 `current` 行，供 hub 投影/管理路径使用 |
| `VerifyCredential(ctx, token, nodeID)` | 形状检查 → SHA-256 查找 → 常量时间比较 → `node_id` 绑定 → revoked → `current` 直接接受，`retiring` 只在 `not_after` 前接受；`pending` 不接受 |
| `RevokeCredentials(nodeID)` | 把该节点所有未吊销行置 `revoked` 并写 `revoked_at`，幂等 |

错误：`ErrNotFound`（未知 hash，和错误 token 不可区分）、`ErrNodeMismatch`、`ErrRevoked`、
`ErrExpired`（retiring 过窗）。

**节点管理投影**

- `SetNodeCredential` 写 `nodes.credential_hash/prefix/epoch/issued_at/status` 并刷新内存行；
- `MarkNodeStatus` 只允许 `pending_activation|active|revoked|retired`，revoked 首次写
  `revoked_at`，之后不清除；
- `SetNodeMode` 接受 `native|legacy_dual_source|migrating|client`；
- `Hub.RotateNodeCredential` 拒绝 `retired`/`revoked`，保留原 status（pending 占位会变成
  `pending_activation`）；`Hub.RevokeNode` 吊销全部 generation、置 revoked、关闭当前 socket。

### 3.3 panel 管理端点

| 方法与路径 | 请求 | 成功 | 主要失败 |
|---|---|---|---|
| `POST /api/nodes/enroll` | `{node_id,name?,labels?,ttl_seconds?}` | 201 `{enrollment_id,token,node_id,expires_at}`；`no-store` | 400 `invalid_json`/`invalid_node_id`；422 `args_invalid`（TTL 不在 300..604800）；503 registry 未接线 |
| `POST /api/nodes/{id}/rotate` | 空 body | 200 `{token,prefix,epoch,node_id}`；`no-store` | 404 `node_not_found`；403 `node_revoked`；409 `node_retired` |
| `POST /api/nodes/{id}/revoke` | 空 body | 204，无 body | 404 `node_not_found`；409 `node_retired` |
| `DELETE /api/nodes/{id}?confirm=<id>` | confirm 必须重复 id | 204，行置 `retired` | 400 `confirm_required`；404；409 `node_is_home` |

- 四条路由都挂 `requireAdminSession`；匿名 401、非管理员 403、错误方法 405；全局 CSRF
  中间件覆盖写方法（`TestNodeIdentityAuthStatusAndCSRF`）。
- enroll 默认 TTL 为 24h；显式 TTL 低于 5m 或高于 7d 返回 422，不做截断。
- enroll 不创建 `nodes` 行；行只由 Hello 写入（`TestNodeEnrollDefaultTTLAndHashedToken`
  断言 `COUNT(1) FROM nodes == 0`）。
- rotate 的明文只在该响应出现；库中只有 hash 和 prefix（测试断言表中不存在明文 token）。
- revoke 不删行、不删 agent 数据；retire 是软退休，行仍可 `GET /api/nodes` 看到。
- 审计事件：`node.enrollment.created`、`node.credential.rotated`、`node.revoked`、
  `node.retired`。

### 3.4 `/agent` 三路认证

`HandleWS` 的顺序是固定的：预认证 → upgrade/Hello → Hello 后绑定 → attach → Welcome。

1. **预认证（upgrade 前）** `authorized`：
   - dev token / panel token：常量时间比较，命中即 `authPanelToken`；
   - `nct_`：只检查 `nct_` + 32 字节 base64url 的形状，命中 `authNodeCredential`；
   - `enr_`：同样只检查形状，命中 `authEnrollment`；
   - 其他：401，不 upgrade。registry 为空时只接受 panel token。
2. **upgrade + Hello**：读第一帧，要求 `TypeHello`、`Hello.NodeID` 非空、
   `Protocol == protocol.Version`；否则关闭。
3. **Hello 后绑定** `postHelloAuth`：
   - `nct_` → `VerifyCredential(token, hello.NodeID)`；hash 不存在、节点不符、吊销、
     retiring 过窗都返回 false，socket 以 close code **4401** 关闭，不 attach；
   - `enr_` → `ConsumeEnrollment(token, hello.NodeID, remoteIP)`；used/expired/mismatch/
     revoked 都关闭 4401，不 attach；
   - panel token → 不绑定，直接进入 attach（旧路径）。
4. **attach**：Hello upsert；revoked/retired 行拒绝。欢迎帧只在 enrollment 路径携带
   `Credential`；`nct_` 重连和 legacy 路径的 `Welcome.Credential` 为空。

关键性质：

- 预认证不查 hash，因此未认证请求不会因为“token 存在”而 upgrade；只有形状合法的
  `enr_`/`nct_` 才会走到 Hello。“形状合法但未知”的 token 会 upgrade 后被 4401 拒绝，
  这是 WebSocket 无法在 upgrade 后回 401 的取舍，测试 `TestAgentEnrollmentShapeBeforeUpgrade`
  明确区分了这两种情况。
- 同一个 `enr_` 只能消费一次；第二个 agent 重放同一 token 在 Hello 后被 4401 拒绝，
  节点行与当前凭据都不被改写。
- 节点 id 是 agent 在 Hello 里的声明，但 `nct_`/`enr_` 的绑定发生在 hash 校验之后；
   stolen token 不能借另一个 `node_id` attach。

### 3.5 Welcome、agent 落盘与重连

- panel 在 enrollment 路径 `IssueCredential` 后把投影写成 `active/native`，再把明文放进
  `Welcome.Credential`；`nct_` 重连不会再签发第二个 secret。
- agent `handshake` 返回 `Welcome.Credential`，`adoptCredential`：
  - 立即把 `a.opts.Token` 切到新 `nct_`，所以下一次 dial 用它；
  - 配置了 `TokenFile` 时原子写：同目录临时文件 → `chmod 0600` → 写入 → `fsync` →
    `close` → `rename`；父目录 `MkdirAll 0700`；
  - 写盘失败只记 warning，不中断当前会话（“丢的是重启后的凭据，不是当前链路”）；
    没有配置 `TokenFile` 时同样只 warning。
- 启动时 `resolveToken` 只接受 0600 的 token 文件（`perm&0o077 != 0` 直接报错），或
  dev flag/config token；没有 `node.json`/`enroll` 文件路径。文件缺失且无 config token
  时启动失败。
- 测试 `TestAgentPersistsIssuedCredential` 验证：首次 Authorization 是 `enr_`，Welcome
  后文件出现 `nct_`、文件 0600、目录 0700，断链重连的 Authorization 变成该 `nct_`；
  `TestCredentialFileWriteIsAtomic` 验证旧 0644 文件被替换为 0600。

### 3.6 native mode

- `POST /api/nodes` 创建的占位行本来就是 `pending/native`。
- 通过 `enr_` 首次连接时，Hello upsert 对**新行**仍按旧默认写
  `legacy_dual_source`，随后 `enrollmentCredential` 在同一连接内调用
  `SetNodeMode(..., "native")`；最终投影是 `native`（`TestAgentEnrollmentIssuesCredential`
  断言）。
- `nct_` 重连和 legacy 全局 token 路径不改 mode。已有的 legacy 行继续保持
  `legacy_dual_source`，不会被 enrollment 静默改写。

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

go test ./internal/api -count=1
# ok saopanel/internal/api 7.316s
```

相关测试：

- enrollment/credential：`TestEnrollmentCreateConsumeOnce`、`TestEnrollmentRejections`、
  `TestEnrollmentNodeIsolation`、`TestCredentialIssueEpochCurrentAndRotate`、
  `TestCredentialRetiringOverlap`、`TestCredentialVerifyRejectsWrongTokenAndPending`、
  `TestCredentialRevokeIsolation`。
- `/agent`：`TestAgentAcceptsNodeCredential`、`TestAgentCredentialRejectsWrongNode`、
  `TestAgentCredentialRejectsRevoked`、`TestAgentCredentialShapeIsTheOnlyPreAuth`、
  `TestAgentCredentialNeedsRegistry`、`TestAgentGlobalTokenUnchanged`、
  `TestAgentEnrollmentIssuesCredential`、`TestAgentEnrollmentRejectsWrongNode`、
  `TestAgentEnrollmentShapeBeforeUpgrade`。
- 管理端点：`TestNodeEnrollDefaultTTLAndHashedToken`、`TestNodeEnrollExplicitTTLAndValidation`、
  `TestNodeRotateAdvancesEpochAndRetiresOld`、`TestNodeRevokeMarksRowAndRejectsCredential`、
  `TestNodeDeleteConfirmAndRetiredStatus`、`TestNodeIdentityAuthStatusAndCSRF`。
- agent 落盘：`TestAgentPersistsIssuedCredential`、`TestCredentialFileWriteIsAtomic`。

### 4.2 E2E（`docs/evidence/P5a-enroll.md`、`P5a-nct.md`）

两脚本均在当前树编译 panel + agent，基于 `saopanel:formal-latest` 构建临时镜像；
单容器、单 panel、loopback、`ENTRANCE=off`，agent 由脚本手动启动/重启，未改
entrypoint/Dockerfile。

| 验收 | 结果 | 关键观察 |
|---|---|---|
| `scripts/accept-p5a-enroll.sh` | PASS | `POST /api/nodes/enroll` 201，`enr_` 47 字符；enroll 后 `GET /api/nodes count=0`；首个 agent 连接后 `online/active`，Welcome 签发 `nct_LbARAdP4` / epoch 1；token 文件替换为 `nct_`（0600，父目录 0700）；重放同一 `enr_` 被 4401 `enrollment already used` 拒绝；杀进程后用持久化 `nct_` 重启恢复 online/active，文件哈希不变，面板日志 `agent credential verified ... epoch=1 status=current` |
| `scripts/accept-p5a-nct.sh` | PASS | 初始无边凭据投影（`credential_prefix` 空/epoch 0）；`POST .../rotate` 200，`nct_malevzt6` / epoch 1 / 47 字符；投影同步；把 rotate token 写入 `state/node.token` 并重启 agent 后日志出现 `agent credential verified`；`POST .../revoke` 204，节点 `offline/revoked`，重连 4401 且无新的 `link up` |

证据文档同时记录：token 明文未出现在脚本输出、panel/agent 日志或文档中，只记录前缀、
长度、SHA-256；脚本可重复执行（默认清理，`KEEP=1` 保留现场）；`P5a-enroll` 第二次
运行得到 `enr_R6rQ_n_U → nct_5aaz7LxO`，`P5a-nct` 的 `KEEP=1` 轮次得到
`nct_Y_o8Du4W`，结论一致。

### 4.3 其他

- 前端：`npm run typecheck`、`npm run build` 通过（本轮改动不涉及前端，只作为基线
  回归）。
- 全量 Go：lead 提供的本轮结果为通过。本报告在 root 沙箱额外复跑 `go test ./...` 时，
  `internal/paneltls/TestBadPrivateKeyPermissionsRejected` 出现 1 个失败
  （`start error = <nil>, want permission rejection`）；该包不在 P5a 改动/import 范围，
  未作为 P5a 回归处理，但 P5a 收口前应单独复核这条结果，不能据本报告宣称全量全绿。

## 5. 偏差与未做

| 项 | 现状 | 影响 / 后续 |
|---|---|---|
| `node.json` 多 panel 条目 | 未实现。agent 只有单一 token 文件；无 `etc/agent/agent.id`、`etc/agent/enroll`、`node.json` | 无法为 P6 预留多 panel 信任；agent-only 安装仍需人工准备 0600 token 文件 |
| 在线轮换帧 | 未实现 `credential.rotate`/`rotate_ack`、pending/retiring 提升、旧 socket 关闭；rotate 只写库 | 轮换必须由运维替换 token 文件并重启/重连 agent；`P5a-nct` 的 E2E 正是手动重启，不能当成在线轮换证据 |
| `api.token` 轮换 | 未实现；无 `token rotate` CLI、无 `api.token.prev`、无 SIGHUP/mtime reload | BFF/agent 仍只读一份静态 token；轮换窗口与旧 token 60s overlap 不存在 |
| BFF 按 node 解析凭据 | 未实现 `internal/bff/credential.go`/resolver；`api_token_file` 列与每节点解析都没有 | 第二 panel 仍拿不到节点凭据；P5b 的只读 BFF 路径无法闭环 |
| 安装器/entrypoint enrollment | 未实现 `saopanel node enroll-local`、`--enroll-token-file`、容器自动上线；`deploy/` 未改 | 本机/容器安装仍靠复制 token；P5a-6 的验收未执行 |
| 跨主机 | 未验证；E2E 全是同容器 loopback | TLS/WSS、远程节点、跨主机重连未证明 |
| 全局 token 退役 | 未实现窗口/loopback 限制；`authorized` 仍无条件接受 panel-wide token（`TestAgentGlobalTokenUnchanged`） | legacy 连接仍可绕过 enrollment；P5a-7 的 `legacy_global_token_until` 没有落地 |
| 吊销 close code | 实现用 4401 `invalid node credential`；revoke 时 `DropNode` 发 1000 normal close，没有 4403 / `node.revoked` 帧 | agent 靠重连被 4401 拒绝，而不是收到 4403 后停止重连；E2E 观察到的复连行为与 plan 的 4403 语义不同 |
| rotate 前置条件 | 未检查节点 online，也没有 `rotation_in_progress` / pending 过期检查；rotate 可对离线或 pending 行签发 | 并发 rotate 会产生多代 retiring；plan 的 409 `node_offline` 未实现 |
| pending credential 状态 | 仓储不签发 `pending`，也不在 `not_after` 内接受并提升 `pending`；只有 current + retiring | 与 plan 的三态轮换不同，但没有伪称已实现 |
| retire 语义 | 只把行置 `retired` 并关闭 socket，不吊销 credential generation；retired 行在 Hello attach 处拒绝 | 表里仍留有可用 hash，若未来代码绕过 attach 直接 Verify 会接受；当前路径 fail closed 在 attach |
| 管理审计 | 只有 4 类事件（created/rotated/revoked/retired）；没有 `node.id_conflict`、`node.session.replaced`、local enrollment 审计 | plan 的 8 类审计未齐 |
| agent 身份 fail closed | 没有 identity 文件，因此没有 `identity_mismatch`；token 文件缺失直接启动失败 | 路径迁移、旧 8 字节 id 兼容、半写 node.json 的测试都不存在 |

## 6. 下一步

1. **P5a-3**：`agent.id` / `node.json`（多 panel 条目、0600、原子写）、`enroll` 文件、
   `identity_mismatch` fail closed；保持现有 token 文件兼容一版。
2. **P5a-4**：`credential.rotate`/`rotate_ack` 帧、pending → current 提升、retiring
   overlap、4403 + `node.revoked`；把 rotate 从“写库”变成在线协议。
3. **P5a-5**：`nodes.api_token_file`、BFF resolver、`token rotate`/prev/reload；先做
   缺失/模式错 503 与 revoked/retired fail closed。
4. **P5a-6/7**：安装器本机自动 enrollment、容器自动上线；最后才打开
   `legacy_global_token_until` 窗口并做关闭检查。
5. 为上述路径补 E2E：跨主机/TLS、rotate 在线、revoke 4403、旧 token overlap；
   现有两条同容器 E2E 继续作为回归基线。
