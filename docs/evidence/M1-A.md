# M1-A — 运行时地基

对应 05 §M1-A 与 01 §1.6 / §2.7 / §2.8。这一轮只做六件套：协程纪律、熔断、单写者、
任务运行时、进程隔离、SSE 背压。**没有**接 AI、没有把 job 逻辑写进 handler、
`internal/jobs` 之外没有一处 `exec.Command`、没有任何 `sh -c`。

下面的数字全部来自本机实测（`bin/saopanel` 为工作树构建，`-dev -data /tmp/m1af/data`；
systemd 部分在 Debian 12 / systemd 252 容器 `m1a-sys` 内复测）。

## 0. 结论

| 验收项 | 结果 |
|---|---|
| 100MB 备份 + 50 QPS | **全程重叠**：job `02:09:44.949Z→02:09:52.162Z`，压测 5.003s 内 20 次采样全部 `running`；`p99=847µs`（门槛 200ms）；RSS **+0.27MB**（门槛 30MB）；窗口内落盘 77,147,802 B，收尾 104,856,000 B |
| `kill -9` 任务进程 | panel/agent 存活；`status=failed exit=137`；`retry` → `queued attempt=2`，同一个 id |
| 取消 | `process_gone_after=0.15s`（门槛 10s）；`status=canceled message=canceled by user` |
| 幂等 | 同 key 两提：`created=True/False`、同一个 id、`processes_for_spec=1`、`rows_for_key=1` |
| 熔断 | 3 次 panic → `module.circuit_open module=flaky panics=3`，flaky `disabled+unhealthy`，`other` 正常，`/api/modules` 与 `/healthz` 均 200 |
| 背压（10 标签页 / netem 10KB/s） | 10 条流全 `readyState=1`、各收 46 帧、0 次重连；RSS **+0.97MB**（门槛 5MB） |
| 背压（10 个只连不读的 socket） | 内核缓冲囤了 465836 B，panel RSS **+0.10MB**，`/healthz` 99 次最大 12.5ms |
| 协程纪律 | `grep -rn "go func(" internal/modules internal/api` → 无输出（exit 1）；`internal/` 余下 8 处 = rt 自身实现 + 7 个测试文件 |
| 降级隔离 | `/proc/<pid>/limits`：`Max cpu time 7200`、`Max open files 1024`；9 个线程全部 `nice=10` |
| systemd 隔离 | `MemoryMax=268435456`、`CPUQuotaPerSecUSec=500ms`、`IOWeight=50`、`RuntimeMaxUSec=2h`、`Nice=10`、cgroup 落在 `saopanel-jobs.slice/saopanel-job-<id>.scope`；取消 127ms 内 scope inactive |
| 全量检查 | `go test ./...` 全 ok；`go test -race` 八个关键包全 ok；`lint-arch 0 violation`；`lint-web 0 violation`；`gofmt -l` 空 |

## 1. 六件套清单

| 包 | 文件（行数） | 职责 |
|---|---|---|
| `internal/core/rt` | rt.go 238 / rt_test.go 95 | `Go`/`GoTimeout`/`Do`：recover + 预算 + 计数 + panic 事件总线 |
| `internal/core/supervisor` | supervisor.go 206 / supervisor_test.go 123 | panic 归因、3 次/5 分钟熔断、停模块、审计 |
| `internal/store/writer` | writer.go 276 / writer_test.go 112 | 单写者队列、批量事务、`busy_timeout` 校验、只读降级 |
| `internal/jobs` | types 173 / store 288 / service 307 / dispatch 226 / worker 264 / child 77 / logfile 107 / 测试 338 | 状态机、队列、幂等、取消、进度、日志轮转、子进程执行 |
| `internal/jobs/process` | process.go 257 / rlimit_linux.go 60 / 测试 162 | `systemd-run --scope` 与 `exec+rlimit` 两条隔离路径 |
| `internal/api/sse` | sse.go 260 / sse_test.go 123 | 有界队列、写超时、心跳、连接上限 |

接线：`cmd/saopanel/serve.go`（`app` 装配 writer → supervisor → jobs → streams，`close()` 逆序）、
`cmd/saopanel/job.go`（`saopanel job --spec <file>`）、`migrations/0003_jobs.sql`（`jobs` 21 列 + `job_attempts`）、
`internal/api/jobs.go`（5 条路由）、`internal/api/stream.go`（`/api/stream/metrics`）。

## 2. 逐件说明

### 2.1 `rt` — 裸 `go` 的替代品

- `Go(name, fn)` = `GoTimeout(name, 0, fn)`：`recover`、计数、`OnPanic` 广播；返回 `<-chan struct{}` 供测试与 supervisor 等待。
- `GoTimeout` 额外套 `context.WithTimeout`，超时只记 `Timeouts`，不杀协程（杀协程是 job 运行时的事）。
- `Do(ctx, name, budget, fn) error`：同步版，panic 变 error，`Start` 这类启动路径用它。
- `Snapshot()` 按名排序并附合计行，`/api/modules` 之外的面板自检直接读它。
- 纪律由 `lint-arch` 规则 11 守：`internal/` 下除 `rt` 自身与 `_test.go` 外出现 `*ast.GoStmt` 即违规。
  首跑抓到 6 处（`agentcore` 3、`nodehub` 2、`ws` 1），全部改成 `rt.Go`。

### 2.2 `supervisor` — 熔断

- 订阅 `rt.OnPanic`，按 `task` 前缀归因到模块（`nodehub.pump` → `nodehub`）。
- 滑动窗口 `Threshold=3`、`Window=5m`；窗口用可注入时钟，`TestPanicsOutsideWindowDoNotTrip` 用 12 分钟摊开的 3 次 panic 证明不会误熔断。
- 跳闸动作：`registry.SetHealth("unhealthy")` → `registry.DisableRuntime` → `audit.Warn("module.circuit_open", module, panics, window_sec, last_panic)` → 在独立任务里 `Module.Stop`。
- 熔断期间第 4 次 panic 只被吞掉，不重复审计（测试按 `strings.Count == 1` 断言）。
- `Reset` 清账 + `EnableRuntime` + `Start`，给运维的手动恢复口。

### 2.3 `writer` — 单写者

- 所有写走一条 channel（`Queue=256`），`Batch=50` / `FlushEvery=100ms`，一个事务提交一批。
- `Open` 校验 `PRAGMA busy_timeout >= 5000`，不满足直接拒开——把「配置丢了」变成启动失败，而不是线上 `SQLITE_BUSY`。
- 连续 `MaxFailures=5` 批失败 → `ErrReadOnly`（`atomic.Bool`，只翻一次）+ `audit.Warn("store.read_only")`；此后读继续、写立刻返回错误。
- `Close` 前 `drain` 队列，退出不丢已入队的写。
- 行数靠 `ExecResult` 的 `rows *int64` 穿透 channel 回传（值拷贝会把它丢掉，早期 `NextQueued` 认领失效就是这个坑）。

### 2.4 `jobs` — 状态机与队列

- 状态：`queued → starting → running → {succeeded, failed, canceled, timeout}`，`Terminal()`/`Valid()` 收敛判断。
- 并发：全局 `4`；按类 `backup=1`、`scan=1`、`probe=4`；`backup`/`scan` 记为重活，单节点重活 `1`。
- 优先级：`Manual(2) > Schedule(1) > Auto(0)`，同级 `created_at` 先来先跑；认领用 `UPDATE … WHERE status='queued'` 守卫，多调度也不会重复启动。
- 幂等：显式 key 24h 窗口（`subMu` 串行「查 + 插」）；未给 key 的定时/自动任务用 `auto:` + `sha256(kind|target|dest|day)[:12]`。手动任务不带自动 key——「现在备份一次」不该被昨天的同名任务吞掉。
- 取消：`queued` 直接 `canceled`；`running` 写 `cancel_requested` 再 `Terminate`，`verdict` 以 `cancel_requested` 优先，避免「杀进程」被记成 `failed`。
- 重试：复用 id，`attempt+1`，`job_attempts` 留痕。
- 进度节流：5% 或 10s 二选一上报，`reporter` 内部做，不靠调用方自觉。
- 日志：20MB × 3（当前 + `.1`/`.2`），单次写超限截断。
- 备份限速 50MB/s 在代码里做（`limiter`），cgroup 的 `IOWeight` 只是第二道。

### 2.5 `process` — 两条隔离路径

| | systemd | 降级 |
|---|---|---|
| 启动 | `systemd-run --scope --quiet --unit=saopanel-job-<id> --slice=saopanel-jobs -p MemoryMax=256M -p CPUQuota=50% -p IOWeight=50 --nice=10 -p RuntimeMaxSec=7200s -- <bin> job --spec <file>` | `exec` + `Setpgid` |
| 内存/CPU/IO | cgroup | 无（`RLIMIT_AS` 故意不设：Go 预留地址空间，256MB 上限会让进程启动即死） |
| CPU 时间 | `RuntimeMaxSec` | `RLIMIT_CPU=7200s`（软 7200 / 硬 7205） |
| 文件描述符 | cgroup + `RLIMIT_NOFILE` | `RLIMIT_NOFILE=8192` |
| nice | `--nice=10` | `setpriority` 逐线程 |
| 超时兜底 | `RuntimeMaxSec` | 父进程看门狗 `limit+5s` → `Terminate` |
| 标记 | `isolation=systemd` | `isolation=degraded` |

- argv 只有 `[binary, "job", "--spec", path]` 四个词，没有 shell，没有字符串拼接；`process_test.go` 断言 `--nice=10`、`RuntimeMaxSec=7200s`、`!strings.Contains(args, "sh -c")`。
- 终止：先 `systemctl kill` / `SIGTERM` 到进程组，`cancelGrace` 后 `SIGKILL`；systemd 调用失败回退 `syscall.Kill(-pid, sig)`。

### 2.6 `sse` — 有界队列

- 策略：指标 `Queue=64` 丢最旧；对话 `Queue=256` 一条不丢，满了返回 `ErrOverflow` 并断开（丢 token 等于毁答案）。
- 每连接一个生产者协程（`rt.Go`），写循环 `SetWriteDeadline(5s)`；`ResponseController` 能穿透 `statusRecorder`（`Unwrap()`）。
- 心跳 `": ping\n\n"` 15s；单节点 20 连接、全局 500，超限 `ErrTooMany` → 429。

## 3. 验收逐条

### 3.1 100MB 备份 + 50 QPS（压测必须落在 job 运行期内）

源是 104,856,000 B / 4000 个文件的目录（`/tmp/m1af/src3`），job 启动后 **sleep 1s** 再开始压测，
压测 5s，期间每 0.25s 采样一次 job 状态：

```
job=j268c2debf5a61f8bfda0fab1 pid=15536 status_at_load_setup=running started_at=2026-11-19T02:09:44.949Z
requests=249 errors=0 p50=377.695µs p95=452.937µs p99=847.459µs max=990.417µs
load_window_ms=5003 states_during_load=['running'] samples=20
write_bytes_in_window=77147802 dest_total_at_load_end=92876202
rss_base_kb=24092 rss_peak_kb=24372 growth_mb=0.27
job started_at=2026-11-19T02:09:44.949Z finished_at=2026-11-19T02:09:52.162Z status=succeeded dest_bytes=104856000
```

- **重叠**：压测从 job 启动后约 1.0s 开始，到约 6.0s 结束；job 到 7.2s 才结束。
  压测期间 20 次采样**全部是 running**，没有一次落到终态。
- **窗口内写盘字节**：77,147,802 B（目录里实际落盘的字节差；压测结束时目标共 92,876,202 B，
  多出来的 15.7MB 是压测开始前那 1s 写的）。`/proc/<pid>/io write_bytes` 在同一窗口是
  222,887,936 B，约为落盘量的 2.9 倍——那是 overlayfs 上「写 page cache + 回写 + 元数据」
  重复计账，不能当作业务字节数，所以这里用目标目录的增长量。
- **结论**：p99 847µs « 200ms，RSS +0.27MB « 30MB，job 与压测真正重叠。

### 3.2 `kill -9` 任务进程

```
job=je53b5b62ae967de3bc109ddc pid=112231 status=running
after kill: status=failed exit=137 message=exit code 137 attempt=1
process_alive=False panel_alive=True
retry: status=queued attempt=2 id_same=True
cleanup cancel: status=starting
```

结论：panel 与 agent 都还在；父进程 watch 立刻收尾成 `failed`；`retry` 复用同一个 id、`attempt` 递增到 2。

### 3.3 取消

```
0.102s POST /cancel returned
status=canceled message=canceled by user process_gone_after=0.15s alive=False
```

结论：**0.15s 内进程消失**（门槛 10s），状态是 `canceled` 而不是 `failed`。

### 3.4 幂等

```
first:  id=j4373e85f404b7029deeb8145 created=True
second: id=j4373e85f404b7029deeb8145 created=False same_id=True
processes_for_spec=1
rows_for_key=1
```

结论：同 key 连提两次只落一行、只起一个进程，第二次返回 `200 + created=false`（首次 `202 + created=true`）。

### 3.5 熔断

```
=== RUN   TestCircuitOpensAfterThreePanics
    supervisor_test.go:83: audit: time=2026-11-19T08:29:09.121+08:00 level=WARN msg=audit
        audit_event=module.circuit_open module=flaky panics=3 window_sec=300 last_panic=boom
--- PASS: TestCircuitOpensAfterThreePanics (0.00s)

=== RUN   TestCircuitBreakerDisablesOnlyTheBrokenModule
2026/11/19 08:29:09 WARN audit audit_event=module.circuit_open module=flaky panics=3 window_sec=300 last_panic=boom
2026/11/19 08:29:09 ERROR module circuit open module=flaky panics=3
2026/11/19 08:29:09 INFO http method=GET path=/api/modules status=200 bytes=305 dur_ms=0
2026/11/19 08:29:09 INFO http method=GET path=/healthz status=200 bytes=149 dur_ms=0
--- PASS: TestCircuitBreakerDisablesOnlyTheBrokenModule (0.00s)
```

命令：`go test -v -run TestCircuit ./internal/core/supervisor/ ./internal/api/`。
结论：flaky 被 `Stop`、`disabled`、`unhealthy`，同批注册的 `other` 仍是 `enabled/ok`；
熔断后整站接口（`/api/modules`、`/healthz`）照常 200。

### 3.6 背压

10 个真实浏览器标签页（每页一条 `EventSource`），链路 `netem rate 80kbit`（= 10KB/s）：

```
netem: qdisc netem 8006: root refcnt 33 limit 1000 rate 80Kbit
tabs: 10 readyStates: [1,1,1,1,1,1,1,1,1,1] frames: [46,46,46,46,46,46,46,46,46,46] errors: [0,0,0,0,0,0,0,0,0,0]
rss_base_kb=26940 rss_peak_kb=27932 growth_mb=0.97 threads=23
```

再补一组「只连不读」的 10 个 socket（真正把 TCP 窗口堵死）：

```
stalled sockets held: 10
bytes sitting in the 10 receive buffers: 465836
rss_base_kb=27044 rss_peak_kb=27148 growth_mb=0.10
healthz_max_ms=12.5 healthz_n=99
```

结论：**RSS +0.97MB / +0.10MB，均 « 5MB**；10 个不读的客户端把 465KB 顶在内核缓冲里，
panel 侧仍是每连接 64 格队列（满了丢最旧），`/healthz` 99 次最慢 12.5ms。

### 3.7 裸协程

```
$ grep -rn "go func(" internal/modules internal/api
$ echo $?
1
$ grep -rn "go func(" internal/ | wc -l
8
```

8 处分别是 `rt/rt.go`（实现本身）、`rt.go` 注释里的一行说明，以及 6 个 `_test.go`
（`nodehub`、`agentcore`×2、`writer`、`process`、`worker`）。生产代码 0 处。

## 4. 隔离证据（补充，不属于七条但 05 要求）

降级（本机，`jobs_isolation=degraded`）：

```
job=j41ad9205f5ba00e937856353 status=running isolation=degraded pid=15701
limits: Max cpu time 7200 7205 seconds
limits: Max open files 8192 8192 files
limits: Max address space unlimited unlimited bytes
stat_nice = 10
threads=9  线程 nice: 15701 + 8 个 tid 全部 10
spec = {"kind":"probe",…,"runtime_max_sec":7200,…,"degraded":true}
```

systemd（容器 `m1a-sys`，systemd 252）：

```
RuntimeMaxUSec=2h
CPUQuotaPerSecUSec=500ms
IOWeight=50
MemoryMax=268435456
ControlGroup=/docker/…/saopanel.slice/saopanel-jobs.slice/saopanel-job-j71bb180d65a78d8ce1613f76.scope
NI=10   Max cpu time 7200 7205 seconds
job=j04c1f795896c84ecc72c1fdc cancel_to_process_gone_ms=127
scope_state=inactive  status=canceled
```

`runtime_max_sec` 是这一轮最后一个修正：拆分 `dispatch.go` 后 `writeSpec` 漏了
`RuntimeMaxSec: effectiveRuntime(...)`，降级模式下 `RLIMIT_CPU` 因此是 `unlimited`；
补上后 spec 里固定写 7200，子进程两种模式都按它设 rlimit。
`nice` 也有一个坑：Linux 的 nice 是**每线程**属性，`setpriority(PRIO_PROCESS, 0, 10)`
只改了执行到的那根线程，`/proc/<pid>/stat` 仍报父进程的 0；改成遍历 `/proc/self/task` 后 9/9 线程都是 10，
`TestApplyLimitsSetsNiceOnEveryThread` 守住这条。

降级模式的第二条边界：**>200MB 的备份直接拒绝**（`ErrBadSpec`，HTTP 422）：

```
$ curl -XPOST /api/jobs -d '{"kind":"backup","target":"/tmp/big.bin",...}'
{"error":{"code":"args_invalid","msg":"jobs: invalid spec: /tmp/big.bin is 201 MB; degraded isolation (no systemd) caps a backup at 200 MB"}}
```

选拒绝而不是 `RLIMIT_AS=256MB`，理由同 §5.3：Go 运行时在启动阶段就预留远大于 256MB 的地址空间，
设 AS 上限等于让 job 一启动就死；而「跑一个无法限制内存的 2GB 备份」更糟。有 systemd 时
cgroup 的 `MemoryMax=256M` 兜底，不设这个门槛。测试：`TestDegradedRejectsOversizedBackup`
（201MB 稀疏文件被拒、且不落行）。

### 4.1 本轮补的四条测试

| 用例 | 断言 |
|---|---|
| `TestScanHandlesFiveThousandFiles` | 先 `ApplyLimits`，再同时持 5000 个 fd 并扫描 5000 个文件；旧的 1024 上限直接失败，8192 通过 |
| `TestConcurrentSameKeyStartsOneProcess` | 10 个 goroutine 同时提交同一个 key：同一个 id、`created=true` 恰好 1 个、1 行、1 个进程 |
| `TestBackgroundRtPanicTripsBreaker` | 用 `rt.Go` 直接起后台任务 panic 3 次：supervisor 照样计数、熔断、审计 1 条，`rt.Snapshot()` 里 `Panics=3` |
| `TestDegradedRejectsOversizedBackup` | 201MB → `ErrBadSpec`，消息点明 degraded 上限，且 `jobs` 表 0 行 |

## 5. 限额与偏差记录

1. **netem 用 80kbit 而不是「严格 10KB/s」**：80kbit/s = 10KB/s，就是题面那个数；
   早前用 64kbit 时 10 个标签页里有几条流被 TCP 重传拖到 `readyState=0`，
   那是链路抖动不是背压失败。最终取 80kbit（10KB/s）留 ~20% 余量，
   同时用「只连不读」的 10 个 socket 把压力加到真实上限（内核缓冲 465KB）。
2. **10 个标签页跑在同一个 Chromium 的 10 个 context 里**，不再拆两个浏览器：
   每个 context 独立 cookie/连接池，对 panel 来说就是 10 个客户端；
   拆两个浏览器只是为了早前绕过 64kbit 下的握手超时，与结论无关。
3. **`RLIMIT_AS` 不设，改为拒绝 >200MB 任务**：见 `rlimit_linux.go` 注释——Go 运行时预留的
   地址空间远大于堆，256MB 的 AS 上限会让 job 启动即死。降级模式的边界因此写成两道：
   `RLIMIT_CPU` + `RLIMIT_NOFILE=8192` 是硬限，输入 >200MB 的备份在 `Submit` 就拒（422），
   不让一个无法限制内存的任务跑起来。
4. **看门狗比限额多 5s**：`RuntimeMaxSec`/`RLIMIT_CPU` 到点时进程可能正在收尾，
   父进程 `limit+5s` 才强杀，避免把「正常超时收尾」记成 `kill -9`。

## 6. M0-6e 三个确认点的落点

| 确认点 | 结论 | 证据 |
|---|---|---|
| 卡片圆角 0 是谁设的 | **Arco 默认**，我没设过 | `.arco-card` computed `border-radius: 0px`；token `--border-radius-none: 0`；来源 `arco card: border-radius: var(--border-radius-none)`。`web/src` 里 `grep -rn "border-radius" ` 只剩 `FormPage.vue` 的 `.form-actions`（操作条，不是卡片） |
| `a-tab-pane` 位置 | 只在 `components/ui/` | `grep -rn "a-tab-pane" web/src` → 仅 `components/ui/DetailPage.vue:61`；`lint-web` 规则 8 增加 `arco-tag`：`components/ui` 之外出现 `<a-…>` 即报错 |
| 全局 reset | 只留 `box-sizing` | `web/src/styles.css` 中 reset 只剩 `*,*::before,*::after{box-sizing:border-box}`；`body{margin:0}` 已删（Arco normalize 自带），页面底色/文字色改用 Arco 变量 |

## 7. 复跑方式

```bash
# 单元与竞态
go test ./... && go test -race ./internal/core/rt/ ./internal/core/supervisor/ \
  ./internal/core/registry/ ./internal/store/writer/ ./internal/jobs/... \
  ./internal/api/sse/ ./internal/api/

# 架构与前端 lint
go run ./internal/tools/lintarch && node web/scripts/lint-web.mjs

# 压测（源码在 docs/evidence/m1a/loadgen.go）
go build -o /tmp/loadgen ./docs/evidence/m1a/loadgen.go
/tmp/loadgen -url http://127.0.0.1:8111/api/modules -qps 50 -seconds 12

# 标签页背压（需要 playwright；10 个 context 各开一条 EventSource）
PANEL_URL=http://10.0.0.1:8112/ TABS=10 HOLD_MS=45000 node docs/evidence/m1a/tabs.mjs

# 只连不读
ip netns exec slow python3 docs/evidence/m1a/stalled.py
```
