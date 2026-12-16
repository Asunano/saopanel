# 分片上传（P8 upload sessions）

状态：已实现于 `internal/agentcore/api_uploads*.go`、`internal/core/uploadrepo`、
`internal/api/nodes_upload_chunked.go`、`web/src/api/file.ts`。

同步的 `POST /v1/files/upload` 仍然存在，但它把整个 body 读进内存（BFF 64 MiB，
agent 64 MiB），GB 级文件不能用。本协议把一次上传拆成“元数据 → 有序分片 → 提交”，
数据面从不整体进入内存。

## 1. API

### 1.1 init

```http
POST /v1/files/uploads
Authorization: Bearer <agent token>
X-Approval-Token: <panel approval, tool=files.upload>
If-None-Match: *
Idempotency-Key: <uuid>
Content-Type: application/json

{"path":"/data/www/app.tar.gz","size":73400320,"sha256":"<optional>","mode":"0644"}
```

- approval 在这里花费一次，`args_hash` 绑定整个 JSON（path/size/sha256/mode）。
- `If-None-Match: *` / `If-Match: "file:<sha256>"` 与同步 upload 语义相同；
  init 时检查，并把结果（create / overwrite + expected etag）存进 session。
- 成功 `201`：

```json
{"upload_id":"<32 hex>","upload_url":"/v1/files/uploads/<id>","path":"/data/www/app.tar.gz",
 "size":73400320,"chunk_size":8388608,"chunks":9,"max_bytes":8589934592,
 "expires_at":"2026-12-08T07:00:00Z"}
```

`Idempotency-Key` 让 init 的网络重试重放同一个 session，而不是再占一个配额。

### 1.2 chunk

```http
PUT /v1/files/uploads/{upload_id}/chunks/{index}
Authorization: Bearer <agent token>
Content-Type: application/octet-stream

<raw bytes>
```

- index 从 0 开始；第 `i` 片长度 = `min(chunk_size, size - i*chunk_size)`。
- 只接受 `index == received_bytes / chunk_size`：
  - 更大的 index → `409 upload_out_of_order`；
  - 已提交的 index 且字节相同 → `200`（重试幂等）；
  - 已提交的 index 但字节不同 → `409 upload_chunk_conflict`；
  - 长度不符 → `422 upload_size_mismatch`，临时文件截回已提交前缀。
- 不需要 approval；`upload_id` 是 128-bit 随机值，由 init 的 approval 创建。
- agent 用 256 KiB 缓冲流式写入 `<root>/state/uploads/<id>.part`。

### 1.3 complete

```http
POST /v1/files/uploads/{upload_id}/complete
```

- `open → completing` 的条件 UPDATE 是单写者锁：并发 complete 只有一个 200，
  另一个得到 `409 upload_conflict`（或等到 session 删除后的 404）。
- 校验：临时文件大小 == `size`，可选 `sha256` 匹配，init 记录的 precondition
  仍然成立（create-only 目标仍不存在 / overwrite etag 未变）。
- 通过唯一的写 pipeline 写入目标：snapshot → 目标目录临时文件 → fsync →
  原子 rename → 回读校验 → audit。返回与同步 upload 相同的 `FileWriteResult`。
- `sha256` 不符 → `422 upload_hash_mismatch`，目标完全不被触碰。
- 成功后的结果（`FileWriteResult`）随 session 保留 1h：complete 的 200 因断线丢失时，
  重试返回同一份结果（`state=done`），不会再跑一次 pipeline、也不会再碰目标。
- 任何 complete 失败都会删除 session 与临时文件；session 不可续传。

### 1.4 cancel

```http
DELETE /v1/files/uploads/{upload_id}
```

删除 session 和临时文件。这是 stop-loss，不需要 approval；`completing` 状态下
返回 `409`，由提交方负责收尾。

## 2. 限制

| 项 | 值 | 常量 |
|---|---|---|
| 单文件 | 8 GiB | `uploadMaxBytes` |
| 分片 | 8 MiB | `uploadChunkSize` |
| 并发 session / 节点 | 8 | `uploadMaxSessions` |
| 临时空间配额 / 节点 | 16 GiB（按声明 size 预留） | `uploadTempQuotaBytes` |
| 过期 | 24h | `uploadSessionTTL` |
| 清理循环 | 5 min | `uploadCleanupEvery` |
| complete 结果保留 | 1h | `uploadDoneRetention` |
| 分片读超时 | 10 min（handler 内延长） | `uploadChunkReadTimeout` |
| complete 写超时 | 30 min | `uploadCompleteTimeout` |

- 临时目录 `<root>/state/uploads` 0700，文件 0600。
- complete 复用现有写 pipeline：先在目标目录写临时文件、fsync、再原子 rename。
  因此提交一个 8 GiB 文件时磁盘峰值约为 2× 文件大小（staging + 目标目录临时文件），
  节点需要预留相应空间；这是保留 snapshot/verify/rollback/audit 的代价。
- 过期清理只删除 `open` 行；`completing` 超过 1h 没有心跳会回到 `open`；
  `done` 行保留 1h 后删除（目标文件不受影响）。
- 启动时清空上一进程的所有 session 与临时文件：进程重启后没有请求还在流式传输。
- 孤儿扫描只删除 `<32 hex>.part` 且 1h 内没有修改的文件，避免误删“建文件→插行”
  窗口中的新 session。
- 分片请求不写 request-level audit 行（一次 GB 上传会是上百行）；complete 的
  pipeline audit 行通过 `ApprovalID` 关联 init 花费的 approval jti。

## 3. 错误码

| code | HTTP | 含义 |
|---|---|---|
| `upload_unavailable` | 503 | agent 没有 data root / node DB，分片上传未接线 |
| `upload_not_found` | 404 | session 不存在、已提交或已取消 |
| `upload_expired` | 410 | 超过 24h，行与临时文件已删除 |
| `upload_conflict` | 409 | 正在 complete / cancel，或 CAS 失败；done 结果已过期时也可能出现 |
| `upload_out_of_order` | 409 | 跳过了前一个 index |
| `upload_chunk_conflict` | 409 | 同一 index 的重传字节不同 |
| `upload_incomplete` | 409 | 临时文件大小不是声明的 size |
| `upload_size_mismatch` | 422 | 分片长度不符 |
| `upload_hash_mismatch` | 422 | 整文件 sha256 不符 |
| `upload_quota_exceeded` | 507 | session 数或临时字节配额已满 |

## 4. BFF 与 Web

- BFF 路由同时挂 `/api/v1/files/uploads...` 与
  `/api/nodes/{id}/v1/files/uploads...`，每个都是 admin-only。
- init 缓冲最多 64 KiB 的 JSON，并由 BFF 铸造 `files.upload` approval；
  chunk 把 `r.Body` 直接交给 `bff.ProxyRequest.Body`（loopback 与 tunnel 都支持
  未知长度的流），不铸 approval；complete/cancel 也不铸 approval。
- tunnel transport 对 `Body` 声明 `UnknownBodyLen`，按 frame 转发，因此 GB 上传
  可以走 `/agent/tunnel`，不需要 loopback 地址。
- Web：`file.size > 64 MiB` 时走分片，否则沿用同步 upload。分片用
  `File.slice()` + XHR，逐片重试两次（网络错误/5xx），进度按已发送字节折算；
  取消按钮 abort 当前 XHR 并 `DELETE` session。
- `Idempotency-Key` 由浏览器每个文件生成一次（`crypto.randomUUID`），init 重试
  不会创建第二个 session。

## 5. 未迁移的 GB 消费者

以下消费者今天仍是同步/本地路径，**没有**改成调用分片上传：

- **Docker build context**：`internal/agentcore/docker_build.go` 读取 agent 自己
  inbox 下的 `.tar.gz`，BFF 尚无上传路由。等 build 入口落到面板时，应先把 tar
  传到目标路径（分片），再把路径交给 build，而不是给 docker 再造一个流式入口。
- **站点备份/恢复**：备份归档由 agent 生成在 `state/backups`，restore 读取
  agent 本地路径；导出走下载，不需要上传。
- **数据库备份/恢复**：dump 由 agent 写本地文件，restore 用备份 id；没有 GB 级
  body 进入 API。
- 这三个入口继续使用现有同步路径是安全的：它们的 body 都是小 JSON。真正需要
  GB body 时统一走本协议，避免出现第二个写用户文件的入口。
