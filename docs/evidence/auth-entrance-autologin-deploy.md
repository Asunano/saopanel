# 登录入口自动登录绕过修复部署 0.5.2-dev

> 2026-12-13。生产 `23.94.128.9`。

## 问题

`entranceGet` 在有有效 `sp_session` 时会自动签发 gate 并 302 到 `/`。
用户看到登录页、输入错误密码、进入忘记密码、刷新后被旧 session 自动放行。

## 修复

- `entranceGet` 始终渲染登录/忘记密码页。
- 不再根据已有 session 自动 `issueGate` 或跳转。
- 只有密码/2FA POST 成功后才签发 `sp_session` + `sp_gate`。
- 不清除旧 session（避免影响其他已登录标签页），但入口 GET 不再使用它。
- 回归测试覆盖：
  - 有效 session + GET entrance 显示登录，无 Set-Cookie/302
  - 错误密码 + 忘记密码刷新无法进入
  - 忘记密码不签发认证 cookie
  - 成功登录仍签发两个 cookie
  - logout 仍清除两者

## 部署

```text
saopanel 0.5.2-dev
```

备份：

```text
/root/deploy-252-backup-20261213-133132/
```

## 生产回归

```text
login 200
wrong password 401
forgot 200
after refresh: / 404, /api/auth/session 404
cookies: no sp_session/sp_gate
/healthz 200
nodes_online=1
saopanel active
saopanel-agent active
```

## 验证

```text
go test ./... -count=1      PASS（85 ok）
lintarch                    0 violations
```

未做浏览器 2FA 点击测试；已有 Go 回归覆盖入口 session/gate 行为。
