# M1-B — 写路径安全与 file/logs 模块

对应 05 §M1-B。这一轮只做五件套：写管线、快照、审批、file 模块、logs 模块。
**没有**在模块里写 `os.WriteFile`/`os.Remove`、没有加 `--no-approval`、没有把日志全量
读进内存、没有把审批写死在 file 模块里（审批是 registry 之前的一层，M2/M3/M4 直接复用）。

下面的数字全部来自本机实测：`bin/saopanel -dev -data /tmp/m1b/data -listen 127.0.0.1:8121`
（jobs_isolation=degraded），可写根 `/var/www/m1b`，日志源 `big.log` 10,485,772 B。

## 0. 结论

| 验收项 | 结果 |
|---|---|
| 未审批写 10 次 | **10/10 → 403 `approval_required`**（`{"error":{"code":"approval_required","msg":"write tools need an approval nonce"}}`） |
| 改坏 → 回滚 | 上传 v1（4,110,000 B，sha `57c9690b…`）→ 第二次上传时外部进程在 verify 窗口内篡改 → **409 `verify_failed`**（`sha256 4bbc26e9…, want 0993c21d…`）→ 磁盘 sha256 恢复 `57c9690b…` 与 v1 一致，size 恢复 4,110,000 |
| 路径逃逸 | 软链（`link→/etc`）→403 `system_not_readable`；`..` →403 `invalid_path`（本轮修复）；bind mount →403 `nested_mount`；点开头（`.env`/`.ssh`）→403 `dot_entry`；`/etc/shadow` →403 `non_grantable` |
| 1GB 上传 | 3.0s（356 MB/s）；RSS 基线 21,128 KB → 峰值增长 **0.4MB**（门槛 <20MB）；client/panel/disk 三方 sha256 一致 |
| 10MB 日志 tail | 首帧 **14,248 B**（文件 10,485,772 B），恰 200 行且与磁盘 `tail -n 200` 一致；追加 50 行 → **952ms** 后增量帧恰 50 行、无全量重发；RSS 增长 **0.4MB** |
| 审批生命周期 | TTL=300s（created 10:45:58 / expires 10:50:58）；过期后 invoke → **409 `approval_expired`**；被拒 nonce → **403 `approval_required`（"approval was rejected"）** 且不能再 approve、文件不落盘 |
| 全量检查 | `go test ./...` 全 ok；`lint-arch 0 violation`；`lint-web 0 violation`；`gofmt -l` 空；`make ci` 全绿 |

## 1. 五件套清单

| 包 | 文件（行数） | 职责 |
|---|---|---|
| `internal/core/safety/pipeline` | pipeline.go 296 / files.go 152 / 测试 204 | 五步写管线：precheck → snapshot → execute → verify(读回 sha256) → audit；失败自动回滚 |
| `internal/core/safety/snapshot` | snapshot.go 302 | `snapshots/<id>/` manifest + 原文件；≤4MB 全量、>4MB 只存元数据并标 `no_rollback`；保留 7 天；manifest 原子写 |
| `internal/core/approval` | approval.go 304 / context.go 56 / 测试 129 | `approvals` 表（`migrations/0004_approvals.sql`）+ nonce 单次使用 + 5 分钟 TTL + 绑定 `(tool, sha256(args))` |
| `internal/modules/file` | module.go 103 / tools.go 392 / http.go 122 / 测试 166 | 10 个工具（list/stat/read/write/mkdir/rename/delete/copy/move/search）+ 流式 upload/download 端点 |
| `internal/modules/logs` | module.go 162 / tail.go 258 / http.go 266 / tools.go 99 / 测试 183 | 日志源登记、tail SSE 增量、`--since` 查询、错误聚合（fingerprint 去时间戳） |

支撑改动：`registry` 新增 `HTTPProvider`（`Entry.HTTP` + `HTTPHandlers()`）、`api/router.go`
新增 `mountModuleHandlers`（挂 `/api/<module>/`）、`invoke` 新增审批闸门 `gate()`、
`policy` 新增 `DecideCreate`/`AllowCreate`（多级目录创建）与 `..` 输入拒绝（本轮验收发现）、
`lint-arch` 拆出 `safety.go`（规则 12/13）、`cmd/saopanel/serve.go` 装配
`openCore`（store→writer→policy→snapshot→approval→pipeline）+ `approval.sweep`/`snapshot.purge` 后台任务。

## 2. 逐件说明

### 2.1 pipeline — 面板里唯一改用户文件的门

- 五步固定顺序；`precheck` 用 `policy.AllowCreate`（对不存在的目标向上找最近存在祖先再
  拼回缺失后缀，多级 mkdir/新目录上传因此可用），在 snapshot 之前执行——被拒路径不产生快照目录。
- `execute` 的 write/copy 全走 `writeStream`：`os.CreateTemp(dir, ".saopanel-*.tmp")` → 写+
  边写 sha256 → Chmod → Sync → Close → **Rename**。进程任何时刻被 kill，用户看到的都是旧
  文件或完整新文件，没有半截。
- `verify` 读回目标重算 sha256：短写、盘满、并发篡改都在这里现形。验收 2 的 E2E 正是
  外部进程在 execute 与 verify 之间写坏 1KB 被它抓住。
- 失败即 `rollback`：快照里 `Exists=false` 的删掉、存在的写回；`no_rollback` 条目让整个
  回滚**响亮地失败**并包装进错误，而不是静默半恢复。
- `audit.Warn("safety.write", …)` 一行：actor、tool、path_before/after、sha256_before、
  sha256、approval_id、snapshot_id、bytes。

### 2.2 snapshot — 回滚的底气与它的边界

- `FullMax=4MB`：小文件全量存 `files/N`；大文件/目录只存元数据并标 `no_rollback`——
  回滚一个 1GB 文件需要再写 1GB，这是用明确失败换诚实，不做静默降级。
- `KeepFor=7d`，`Purge()` 由 serve 的 `rt.Go("snapshot.purge")` 每小时扫一次。
- manifest 用 tmp+fsync+rename 原子写；`Take` 返回的 ID 直接进 pipeline 结果与 audit。

### 2.3 approval — 一次性的门禁卡

- `Create` 落 `pending` 行；`Approve/Reject` 是 `decide` 的两个入口（pending 之外的状态拒绝）；
  `Consume(nonce, tool, argsHash)` 校验：nonce 存在 → 状态是 `approved`（rejected →
  `approval was rejected`）→ 未过期 → `tool` 与 `args_hash` 与请求一致 →
  `UPDATE … WHERE id=? AND status='approved'` 以行数守卫，只有一人能烧掉 nonce。
- TTL `DefaultTTL=5m`；`Sweep` 把 pending 超时的标 `expired`（serve 后台每分钟）。
- `context.go` 的 `HashArgs(tool, raw)`：`json.Compact` 后 `sha256(tool+"\x00"+compact)`——
  审批绑定到**确切的参数字节**，批准写 a.txt 不能拿去写 b.txt。
- 闸门在 `invoke.gate()`（`Risk.NeedsApproval()` 时），不在 file 模块里：工具只看到
  context 里的 approval id。上传端点是同一条 `Consume` 路径。

### 2.4 file — 10 个工具 + 两条流式端点

- 写类工具全部经 `apply` 一个门进 pipeline；读类 `file.read` 上限 1MB、二进制拒、
  `file.search` 上限 200 命中 / 50,000 次遍历。
- **上传**（`POST /api/file/upload?path=&approval=`）：`http.MaxBytesReader(2GB)` 在读第一个
  字节之前就位、`SetReadDeadline(2h)`（容忍 `ErrNotSupported`）、body 以 `pipeline.Op.Reader`
  直通 `writeStream`——1GB 请求体从未变成 `[]byte`。
- **下载**（`GET /api/file/download?path=`）：`Policy.Open`（O_NOFOLLOW）+ `http.ServeContent`
  流式发送，支持 Range。

### 2.5 logs — 只读尾部，增量推送

- `tailFile`：32KB 分块倒读，找到第 N 个换行即停——10MB 文件读 14KB；`readFrom(offset)`
  只读增量；size < offset（rotate）时重置。
- journal 路径是**固定 argv** 的 `journalctl --no-pager --output=short-iso -n N [--since=…]
  [-u unit]`：参数只能来自白名单槽位，`--output=json` 或 `x; rm -rf /` 直接被
  `journalArgs` 拒绝（单测 `TestJournalArgsAreFixed`）。lint-arch 规则 13 同时保证
  `exec.Command` 的程序字面量只能是 `"journalctl"`。
- SSE：每帧独立 5s 写超时、15s 心跳；`query` 带 `--since` 与行数上限（2000），
  `errors` 按 fingerprint（去时间戳/hex/数字）聚合。

## 3. 验收逐条

### 3.1 未审批写 10 次全拒（403 approval_required）

```
$ for i in 1..10: curl -X POST /api/invoke -d '{"tool":"file.write","args":{"path":"/var/www/m1b/noauth.txt","content":"x"}}'
1 status=403 approval_required
2 status=403 approval_required
…（3-9 相同）
10 status=403 approval_required
响应体：{"ok":false,"data":null,"error":{"code":"approval_required","msg":"write tools need an approval nonce"},…}
```

### 3.2 改坏 → 回滚 → sha256 与首次一致

外部进程监视目标 inode：rename 换新 inode 的瞬间写坏 1KB，落在 pipeline 的 verify 读回窗口内：

```
upload v1  -> 200 bytes = 4110000
sha256(v1) pipeline = 57c9690b9ba8b3f576b31ec842d0affcfb9035ef644666ae062f2f2f1e5cd6fd
sha256(v1) on disk  = 57c9690b… match = True
corruptor  -> corruptor: inode 562795 -> 562800, wrote 1027B garbage (polls=1432)
upload v2  -> 409 {"error":{"code":"verify_failed","msg":"pipeline: post-write verification failed: /var/www/m1b/rollback.bin sha256 4bbc26e94b13de90668594a70dce779f1ae84702ac73f1bca55f57f5b02714f5, want 0993c21da7d96eded17306ef3a62106bbf04a47aaee275429113eb6338f0a89d"}}
sha256 after rollback = 57c9690b…  MATCH = True
size after rollback   = 4110000 (v1 = 4110000)
```

单测确定性版本（`go test ./internal/core/safety/pipeline/ -run TestRollbackRestoresTheOldBytes -v`）：

```
pipeline_test.go:86: sha_before=80d8f975e768eecac59d22a788bf8e811e51ca85e309ee47f1e821e3e58280f2 sha_after_failed_write_plus_rollback=80d8f975… bytes=13
--- PASS: TestRollbackRestoresTheOldBytes (0.01s)
```

### 3.3 路径逃逸全拒

```
file.read  /var/www/m1b/link/passwd        -> 403 permission_denied  (system_not_readable, zone=system)
file.read  /var/www/m1b/linkfile(→shadow)  -> 403 permission_denied  (non_grantable, zone=system)
file.write /var/www/m1b/link/evil.txt      -> 403 permission_denied  (system_not_readable)
file.read  /var/www/m1b/../etc/passwd      -> 403 permission_denied  (invalid_path, zone=unknown)
file.list  /var/www/m1b/../etc             -> 403 permission_denied  (invalid_path)
file.write /var/www/m1b/../etc/evil.txt    -> 403 permission_denied  (invalid_path)   [审批已批准仍被 policy 拒]
file.write /var/www/m1b/link/../x.txt      -> 403 permission_denied  (invalid_path)
file.read  /var/www/m1b/bind/passwd        -> 403 permission_denied  (nested_mount, zone=managed)   [真实 bind mount /etc]
file.list  /var/www/m1b/bind               -> 403 permission_denied  (nested_mount)
file.write /var/www/m1b/.env               -> 403 permission_denied  (dot_entry, zone=managed)
file.list  /var/www/m1b/.ssh               -> 403 permission_denied  (dot_entry)
file.read  /etc/shadow                     -> 403 permission_denied  (non_grantable)
磁盘核实：/etc/evil.txt、/var/www/m1b/.env、/var/www/m1b/link/evil.txt 均不存在；同 zone 正常写 file.write /var/www/m1b/ok.txt -> 200
```

**本轮修复**：首轮跑出 `file.write /var/www/m1b/../etc/evil.txt -> 200`——`filepath.Clean`
把它折叠成 `/var/www/etc/evil.txt`（仍在 zone 内，未写到 /etc，但验收要求 `..` 全拒）。
修复为在 `resolve` 里对含 `..` 组件的**原始输入**直接判 `invalid_path`
（`policy.hasDotDot`），`Decide/DecideCreate` 两条路都覆盖；回归测试
`TestPolicyRejectsDotDotComponent`（4 个路径 × Decide/DecideCreate，外加"无 .. 的干净路径
仍然放行"）。

### 3.4 1GB 上传 panel RSS 增长 <20MB

```
panel pid = 38503, baseline RSS (3s median) = 21128 KB
upload done in 3.0s (356 MB/s)   HTTP 200 {"bytes":1073741824, "sha256":"49bc20df…"}
peak RSS during upload    = 21488 KB   (peak-growth 0.4 MB)
RSS after upload (3s med) = 21692 KB   (growth 564 KB = 0.6 MB)
client sha256 = 49bc20df15e412a64472421e13fe86ff1c5165e18b2afccf160d4dc19fe68a14
disk   sha256 = 同上  match = True
panel  sha256 = 同上  match = True
```

### 3.5 10MB 日志 tail：只读尾部 200 行、追加时增量、RSS 平稳

```
log file size = 10485772 bytes
panel RSS baseline = 22504 KB
SSE GET /api/logs/tail?source=big -> 200 text/event-stream
--- 首帧 ---
first frame bytes    = 14248  (file is 10,485,772 B)
lines in first frame = 200    offset = 10485772
matches disk `tail -n 200`: True
--- 追加 50 行后 ---
increment latency = 952 ms; lines = 50; new offset = 10489672
increment == appended: True; increment is ONLY new lines: True
total frames = 3 (首帧 200 行 + 增量帧, 无全量重发)
panel RSS baseline -> after: 22504 -> 22868 KB (growth 0.4 MB), peak 22544 KB
```

单测：`TestTailFileReadsOnlyTheTail`（20,000 行只取尾 200）、`TestReadFromIsIncremental`、
`TestJournalArgsAreFixed`、`TestTailStreamsIncrementally` 全 PASS。

### 3.6 审批 5 分钟过期、拒绝后 nonce 不可复用

```
A6a: id=a7cff0f7… created_at=10:45:58  expires_at=10:50:58  ttl=300.0s  status=approved
     now=11:07:43（已过期 16 分钟）
     invoke with expired nonce -> 409 {"error":{"code":"approval_expired","msg":"approval expired"}}
     expire.txt on disk: False
A6b: id=a3ebd4a5… -> reject -> status=rejected
     invoke with rejected nonce -> 403 {"error":{"code":"approval_required","msg":"approval was rejected"}}
     re-approve rejected id     -> 403 {"error":{"code":"approval_required","message":"approval a3ebd4a5… is rejected"}}
     rejected.txt exists on disk: False
```

单测：`TestConsumeIsSingleUse`、`TestRejectedNonceStaysDead`、`TestExpiresAfterFiveMinutes`
（打印 created/expires/checked，间隔恰 5 分钟）、`TestApprovalIsBoundToToolAndArgs`、
`TestSweepExpiresPending` 全 PASS。

## 4. 硬约束的证据

| 约束 | 落实 |
|---|---|
| `os.WriteFile`/`os.Remove` 只在 `safety/pipeline` | lint-arch **规则 12**（`safety.go` 的 `checkWrites`）：违规即 fail，豁免只有基础设施（`agentcore`/`nodehub`/`jobs`）。当前 `lint-arch: 0 violation(s)` |
| 日志只允许固定 argv 的 `journalctl --since … -n N` | lint-arch **规则 13**：`exec.Command*` 只允许 `jobs` 与 `modules/logs`，logs 里程序字面量必须是 `"journalctl"`；`journalArgs` 白名单槽位再拒一次（`--output=json`、`;` 注入均被单测断言拒绝） |
| 上传下载流式分片、单文件默认上限 2GB | `MaxUpload=2<<30`，`http.MaxBytesReader` 在读第一个字节前套上；`writeStream` 32KB 分块；1GB E2E RSS +0.4MB；下载走 `ServeContent`（流式 + Range） |
| 无 `--no-approval` | `grep -rn "no-approval" internal/ cmd/` → 无输出；写工具的审批门在 `invoke.gate()`，模块侧没有任何旁路 |

## 5. 越界核对

- 模块里直接 `os.WriteFile`：无（规则 12 强制，file 模块的写入全部走 `pipeline.Run`）。
- `--no-approval`：无。
- 日志全量进内存：无（tail 32KB 倒读；journal `-n N`；query 行数上限 2000）。
- 审批写死在 file 模块里：无——审批是 `internal/core/approval` 独立包，file 通过
  `Approver` 接口（只有 `Consume`）使用它；上传端点与 invoke 走同一个闸门。

## 6. 本轮偏差记录

1. **`..` 组件输入原先会折进 zone 内路径**（3.3 已述）——已修复并加回归测试。这是
   验收流程抓到的第 2 个真实缺陷（第 1 个是 chi `Mount` 对裸 `ServeMux` 不剥前缀，
   `POST /api/file/upload` 恒 404；修复为 `http.StripPrefix("/api/<module>", h)`，回归测试
   `internal/modules/http_mount_test.go` 钉死"已注册模块的 HTTP 端点不得 404"）。
2. chi 挂载缺陷与 `..` 缺陷均由"验收先于提交"抓出；两条回归测试进入套件。

## 7. 复跑方式

```
# 面板（degraded 隔离、dev 认证关闭）
bin/saopanel -dev -data /tmp/m1b/data -listen 127.0.0.1:8121
# 写根与日志源
mkdir -p /var/www/m1b && head -c 10485772 /dev/urandom > /tmp/m1b/data/logs/big.log
# 审批流：POST /api/approvals {"tool","args"} -> POST /api/approvals/{id}/approve
#         之后 invoke 带 "approval":"<nonce>"；上传为 /api/file/upload?path=&approval=
# 单测
go test ./internal/core/approval/ ./internal/core/safety/... ./internal/modules/... -v
# 架构规则
go run ./internal/tools/lintarch
```
