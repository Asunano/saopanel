# 入口自动登录修复（错误密码 → 忘记密码 → 刷新进入面板）

> 2026-12-13。仅后端修改，无前端构建、无部署、无 `git add`。
> 环境：Go 1.23.12；所有命令在 `umask 022` 下执行。

## 问题

`internal/api/entrance_login.go` 的 `entranceGet` 在渲染登录页前先检查
`o.hasSession(r)`：只要浏览器还带着一个有效 `sp_session`，就直接
`issueGate` 并 302 到 `next`。

```go
// 修复前
func (o Options) entranceGet(...) {
    if o.hasSession(r) {
        o.issueGate(w, r)
        http.Redirect(w, r, next, http.StatusFound)
        return
    }
    ...
}
```

后果：入口不再是"必须重新输入密码的门"，而是一个凭旧会话自动放行的旁路。
用户看到登录页、输错密码、点"忘记密码"再刷新时，旧会话仍然有效，入口 GET
就补发了 `sp_gate` 并跳回面板。错误密码本身不会吊销已有会话，所以整个序列
可以无新登录进入 `/`。

## 修复

`internal/api/entrance_login.go:34-48`：`entranceGet` 无条件渲染登录/忘记密码
表单，不再检查会话、不再签发 cookie、不再重定向。

```go
func (o Options) entranceGet(w http.ResponseWriter, r *http.Request, next string) {
    o.renderEntrance(w, r, http.StatusOK, o.entranceQueryView(r, next))
}
```

现在只有两个成功 POST 路径会同时签发 `sp_session` + `sp_gate`：

- `entranceLogin`（`internal/api/entrance_login.go:149-150`）：密码验证成功且
  不需要 2FA；
- `entranceSecondFactor`（`internal/api/entrance_login.go:178-179`）：2FA
  验证成功。

第一次运行创建管理员（`Setup`）成功后也走 `entranceLogin` 的同一签发路径；
`/api/security/entrance/reset` 仍会给已认证管理员补发新 epoch 的 `sp_gate`，
这是已登录管理员的显式操作，不属于入口 GET 的自动放行。

### 入口失效后的行为

`gateMiddleware` 对"有效会话但 gate 过期"的浏览器导航仍会 302 到入口
（`internal/api/entrance.go:93`），但入口现在只显示表单。用户必须完成一次
POST 登录才能拿到新 gate，因此该重定向不再构成自动进入。

## 是否在入口 GET 清除旧会话 cookie

**选择：不清除，也不在服务端吊销。**

理由：

1. 入口 GET 无法区分"过期/伪造的 `sp_session`"和"另一个已打开 SPA 标签页的
   有效会话"。清除的是同一个 `Path=/` 的共享 cookie，会把正在使用的 SPA
   标签页一起登出。
2. 入口 GET 是公开页面；若它带副作用地清除会话，任意第三方页面都能通过一次
   导航或图片请求触发登出（logout CSRF）。
3. 修复不依赖清除：`entranceGet` 不再读取 cookie，旧 cookie 对入口没有授权
   作用；无效 cookie 会自行过期，有效 cookie 则按需求继续让已打开的 SPA
   使用 `/api/auth/session`。
4. 服务端会话未被吊销，符合"没有正当理由不吊销有效会话"的约束；输入错误密码
   不应把用户在其它标签页的会话踢下线。

## 回归测试

新增 `internal/api/entrance_autologin_test.go`：

| 测试 | 断言 |
| --- | --- |
| `TestEntranceGetWithValidSessionShowsLogin` | 有效会话 + GET 入口（含 `?next=`）返回 200 登录表单，无 `Location`，无任何 `Set-Cookie`；仅带会话访问 `/` 只得到 302 回入口，SPA 不渲染 |
| `TestWrongPasswordForgotRefreshCannotEnter` | 错误密码 401 且无 `sp_session`/`sp_gate`；随后 `?forgot=1`、刷新入口均 200 且无 cookie；带失效会话访问 `/` 与 `/api/auth/session` 均为 404 |
| `TestEntranceForgotIssuesNoAuthCookies` | 忘记密码 GET 与成功重置 POST 都不签发会话/gate |
| `TestEntranceLoginStillIssuesBothOnSuccess` | 成功登录仍 302 到 `/` 并同时签发两个 cookie，二者可打开面板 |
| `TestSessionEndpointStillWorksForValidSession` | 有效会话 + gate 时 `/api/auth/session` 返回 `authenticated=true`；缺 gate 时仍 404，不构成第二入口 |

更新了两个原本断言旧行为的既有测试：

- `TestGateExpiredWithSessionRedirects`：入口 GET 现在是 200 + 登录表单 + 零
  cookie，而不是 302 + 新 gate；
- `TestResetInvalidatesOldGate`：重置后带旧会话访问新入口只得到登录表单。

保留并通过的既有覆盖：`TestGateLoginOpensRoot`（成功登录签发两 cookie）、
`TestGateLoginSecondFactor`（2FA 仍签发两 cookie）、
`TestLogoutClearsBothCookies`（登出清除会话与 gate）。

## 验证

```text
$ go test ./internal/api/...
ok  	saopanel/internal/api	43.543s

$ go test ./internal/api -run 'TestEntranceGetWithValidSessionShowsLogin|TestWrongPasswordForgotRefreshCannotEnter|TestEntranceForgotIssuesNoAuthCookies|TestEntranceLoginStillIssuesBothOnSuccess|TestSessionEndpointStillWorksForValidSession|TestGateExpiredWithSessionRedirects|TestResetInvalidatesOldGate|TestLogoutClearsBothCookies|TestGateLoginSecondFactor' -v -count=1
--- PASS: TestEntranceGetWithValidSessionShowsLogin (0.00s)
--- PASS: TestEntranceForgotIssuesNoAuthCookies (0.01s)
--- PASS: TestEntranceLoginStillIssuesBothOnSuccess (0.01s)
--- PASS: TestSessionEndpointStillWorksForValidSession (0.00s)
--- PASS: TestGateExpiredWithSessionRedirects (0.00s)
--- PASS: TestLogoutClearsBothCookies (0.01s)
--- PASS: TestResetInvalidatesOldGate (0.01s)
--- PASS: TestGateLoginSecondFactor (0.00s)
PASS
ok  	saopanel/internal/api	0.349s

$ go test ./... -count=1
# 85 个包 ok，0 FAIL（日志 /tmp/saopanel-full-test-final.log）

$ go run ./internal/tools/lintarch
lint-arch: 0 violation(s)

$ make build
>> [release] bin/saopanel
>> [release] bin/saopanel-agent
>> built:
   bin/saopanel                 18M
   bin/saopanel-agent           21M
```

## 变更文件

```text
internal/api/entrance_login.go          # entranceGet 不再自动放行
internal/api/entrance.go                # gate 重定向注释与新行为保持一致
internal/api/entrance_gate_test.go      # 两处旧断言改为“入口只显示表单”
internal/api/entrance_autologin_test.go # 新增回归测试
docs/evidence/auth-entrance-autologin-fix.md
```

未修改前端、部署配置、数据库，也未执行 `git add`/commit。
