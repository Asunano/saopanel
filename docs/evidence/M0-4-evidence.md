# M0-4 证据（条件通过）

采集时间：2026-11-18 18:22–18:31 GMT+8
被测二进制：`bin/saopanel` / `bin/saopanel-agent`，commit `49537c7-dirty`（含 `/api/modules` 的 `enabled` 补齐），release 构建。

## 1. 依赖

### 1.1 `go list -m all` 全文

```
saopanel
github.com/dustin/go-humanize v1.0.1
github.com/go-chi/chi/v5 v5.1.0
github.com/google/pprof v0.0.0-20240409012703-83162a5b38cd
github.com/google/uuid v1.6.0
github.com/gorilla/websocket v1.5.3
github.com/mattn/go-isatty v0.0.20
github.com/ncruces/go-strftime v0.1.9
github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec
golang.org/x/crypto v0.26.0
golang.org/x/mod v0.16.0
golang.org/x/net v0.21.0
golang.org/x/sys v0.23.0
golang.org/x/term v0.23.0
golang.org/x/text v0.17.0
golang.org/x/tools v0.19.0
gopkg.in/check.v1 v0.0.0-20161208181325-20d25e280405
gopkg.in/yaml.v3 v3.0.1
modernc.org/cc/v4 v4.21.4
modernc.org/ccgo/v4 v4.19.2
modernc.org/fileutil v1.3.0
modernc.org/gc/v2 v2.4.1
modernc.org/libc v1.55.3
modernc.org/mathutil v1.6.0
modernc.org/memory v1.8.0
modernc.org/opt v0.1.3
modernc.org/sortutil v1.2.0
modernc.org/sqlite v1.34.5
modernc.org/strutil v1.2.0
modernc.org/token v1.1.0
```

### 1.2 真正进二进制的模块（`go version -m`，不是模块图）

```
dep github.com/dustin/go-humanize v1.0.1
dep github.com/go-chi/chi/v5 v5.1.0
dep github.com/google/uuid v1.6.0
dep github.com/gorilla/websocket v1.5.3
dep github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec
dep golang.org/x/crypto v0.26.0
dep golang.org/x/sys v0.23.0
dep gopkg.in/yaml.v3 v3.0.1
dep modernc.org/libc v1.55.3
dep modernc.org/mathutil v1.6.0
dep modernc.org/memory v1.8.0
dep modernc.org/sqlite v1.34.5
```

agent 只有两个：`gorilla/websocket`、`gopkg.in/yaml.v3`。

### 1.3 逐条说明（白名单见 05 §1 “依赖白名单”）

| 模块 | 来源 / 为什么需要 | 判定 |
|---|---|---|
| `go-chi/chi/v5` | HTTP 路由 | 白名单内 |
| `modernc.org/sqlite` | 纯 Go SQLite，`CGO_ENABLED=0` 与 ARM 交叉编译必需 | 白名单内 |
| `gopkg.in/yaml.v3` | 仅 `internal/config` 解析配置文件 | 白名单内 |
| `golang.org/x/crypto` | `argon2id` 口令哈希 | 白名单内 |
| `golang.org/x/sys` | `x/crypto/argon2` 的 CPU 特性检测 | 白名单依赖的传递依赖 |
| `modernc.org/libc` `mathutil` `memory` `bigfft` `google/uuid` `go-humanize` | `modernc.org/sqlite` 的运行时传递依赖；纯 Go 实现的组成部分，无法单独剥离 | 允许项的必要传递依赖 |
| **`github.com/gorilla/websocket`** | 面板 `/agent` 与 agent 客户端 | **不在白名单**（白名单写的是 `coder/websocket` 或 `nhooyr.io/websocket`）。M0-3 已选用，需你裁决：保留并补白名单，或迁到 `coder/websocket`（约 1 个提交，nodehub + agentcore + 测试） |
| `golang.org/x/mod` `x/tools` `modernc.org/cc/v4` `ccgo/v4` `gc/v2` `fileutil` `google/pprof` `gopkg.in/check.v1` | 只出现在依赖的 **test** 链路（`libc.test` / `sqlite.test` / `yaml.test`），`go version -m` 中不存在 | 不进二进制，仅测试/工具 |
| `golang.org/x/net` `x/term` `x/text` | 模块图中存在，但 `go mod why` 报 “main module does not need module”，`go version -m` 中不存在 | 未构建、未链接 |
| `mattn/go-isatty` `ncruces/go-strftime` `modernc.org/opt` `sortutil` `strutil` `token` | `libc` 的备选平台实现，本平台构建被死代码消除，`go version -m` 中不存在 | 未链接 |

结论：**WS 库确实是 gorilla，且是唯一一处白名单外依赖**。其余全部可归入允许项或其必要传递依赖、测试链路、或未链接的模块图节点。

## 2. `GET /api/modules`

`curl -s -b cookies http://127.0.0.1:18080/api/modules`：

- `modules` 长度 **14**，每项含 `name/title/icon/group/order/path/component/enabled`；
- 全部启用时 `enabled=true` ×14，`disabled=[]`；
- 禁用 `logs` 后同一接口返回 14 项、`enabled=true` ×13，`logs` 项 `enabled=false`，`disabled=["logs"]`。

响应形状（节选）：

```json
{
  "modules": [
    {"name":"dashboard","title":"首页","icon":"home","group":"概览","order":10,"path":"/dashboard","component":"home","enabled":true},
    {"name":"monitor","title":"监控","icon":"speedometer","group":"概览","order":30,"path":"/monitor","component":"","enabled":true},
    {"name":"logs","title":"日志","icon":"file-text","group":"运维","order":70,"path":"/logs","component":"","enabled":false}
  ],
  "groups": ["概览","站点","运维","系统","安全","智能"],
  "disabled": ["logs"]
}
```

## 3. 二进制体积

```
-rwxr-xr-x 1 root root 11M  bin/saopanel
-rwxr-xr-x 1 root root 5.5M bin/saopanel-agent
```

精确字节：

| 构建 | 字节 | 说明 |
|---|---:|---|
| M0-3 (`af3b97e`, 干净 worktree, 同样 flags) | 10,666,136 | 无 SPA、无 session |
| M0-4 被测二进制 | 11,169,944 | 含嵌入 SPA、session、14 模块 |
| **增量** | **503,808 B (0.48 MiB)** | ≤ 3MB |
| M0-5 完成后（`c46f675`，同样 flags） | 11,174,040 | 相对 M0-3 + 507,904 B，仍 ≤ 3MB |

> 本节是 M0-4 当时的记录。M0-6e 已把组件库换成 Arco Design Vue，CSP 的
> `style-src 'unsafe-inline'` 仍然保留，但理由改为 Vue/Arco 的 style 绑定
> （见 `docs/evidence/M0-6e.md` §5.6）。

## 4. CSP 与 Naive UI 内联样式

`curl -sI http://127.0.0.1:18080/`：

```
HTTP/1.1 200 OK
Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'
X-Content-Type-Options: nosniff
X-Frame-Options: DENY
Referrer-Policy: no-referrer
```

Chromium 实测（登录后首页，监听 `securitypolicyviolation` + console）：

- `securitypolicyviolation`：**0 条**；console error/warning：**0 条**；
- 页面存在 **8 个 `<style>`、9 个 stylesheet**（Naive UI 运行时注入）；
- 首个按钮 `getComputedStyle`：`background: rgb(239, 244, 255)`、`border-radius: 9px`、`color: rgb(37, 99, 235)` —— 组件样式已生效，不是 UA 默认样式；
- 侧栏 14 项由 `/api/modules` 渲染。

结论：`style-src 'unsafe-inline'` 是 Naive UI 注入 CSS 所必需，实测未被拦截；`script-src 'self'` 未放宽。

## 5. 禁用 `logs`

配置：

```yaml
data_dir: /tmp/ev-logs
disabled_modules:
  - logs
```

- `GET /api/modules`：14 项，`enabled` 13 项，`logs.enabled=false`；
- 浏览器侧栏：13 项，**“日志”消失**；
- 网络请求：登录后只请求 `/api/auth/login` 与登录页 chunk，**没有任何 `/logs` 页面或模块 chunk 请求**（`log_requests` 仅命中 `login` 字样）；
- 控制台 0 错误。
