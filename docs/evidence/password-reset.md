# 用户密码管理修复与部署

> 2026-12-10。生产 `23.94.128.9`，版本 `0.2.3-dev`。

## 修复内容

### 1. 自助修改密码

```text
POST /api/auth/password
{current_password,new_password}
```

- 必须验证当前密码
- 密码策略：10–200 字符，至少三类字符，不含用户名
- 新密码不能与旧密码相同
- 吊销其他会话，保留当前会话
- 清除 `must_change_password`

### 2. 管理员重置密码

```text
POST /api/auth/users/{id}/password
{current_password,password,force_change?}
```

- 必须验证 **操作管理员自己的当前密码**
- 目标用户旧密码无法验证（只存 argon2id 哈希），这是管理员重置的正常语义
- 默认 `force_change=true`：目标下次登录必须改密
- 吊销目标全部会话
- API Key 不可调用，必须是交互式管理员会话

### 3. 忘记密码（无邮件服务）

新增一次性重置码：

```text
POST /api/auth/users/{id}/password-reset-token
{current_password}
-> {token, expires_at, expires_in}
```

- 管理员在用户页生成重置码，只显示一次
- 15 分钟有效，单次使用，SHA-256 哈希落库
- 用户到登录入口 → “忘记密码？” → 输入用户名、重置码、新密码
- 重置成功后吊销会话，不创建登录会话
- 无用户/令牌枚举；错误统一
- 旧未使用 token 在重新签发时失效

入口：

```text
http://23.94.128.9:29872/ga9CA6FidM/?forgot=1
```

### 4. root 兜底恢复

```bash
saopanel auth reset-password --username <name>
```

- 仅 root 可执行
- 生成一次性临时密码，stdout 显示一次
- 设置 `must_change_password=1`
- 吊销会话和 reset token
- 清除 TOTP/恢复码，避免丢失第二因素后仍无法登录

## 强制改密

- `users.must_change_password` 迁移 0050
- 登录/session/用户列表暴露该标记
- 标记为真时，除 session/logout/修改密码外全部 API 返回 `403 password_change_required`
- SPA 路由锁定到 `/change-password`

## 部署

```text
saopanel       0.2.3-dev
saopanel-agent 0.2.3-dev
commit         9d4a759-dirty
panel schema   0050_password_resets.sql
node schema    0043_database_backup_scope.sql
```

备份：

```text
/root/deploy-password-backup-20261210-141154/
```

生产验证：

```text
/healthz 200 version=0.2.3-dev nodes_online=1
users.must_change_password 列存在
password_resets 表存在
入口 ?forgot=1 200，包含 用户名/重置令牌/新密码/确认/重置密码/返回登录
登录页包含“忘记密码？”
POST /api/auth/password/reset 错误 token -> 401 invalid_reset_token
API Key /api/nodes -> 200（gate 放行仍有效）
Agent root file /etc/hostname -> 200
Docker host -> 200
takeover -> 404
```

## 设计说明

“管理员重置不需要目标用户旧密码”是必要的：面板只保存不可逆哈希，无法校验目标旧密码。现在的安全边界是：

- 自助改密：必须旧密码
- 管理员重置：必须管理员自己的旧密码 + 默认强制目标改密
- 忘记密码：一次性重置码或 root CLI

## 测试

```text
go test ./... -count=1        PASS（81 packages）
lintarch                      0 violations
web typecheck/lint/build      PASS
web tests                     336/336 PASS
```

## 未覆盖

- 生产管理员密码登录/浏览器 UI 实际点击（密码未提供）
- 邮件/SMTP 自助找回（当前无邮件服务；用管理员重置码/root CLI）
- 重置 token 过期清扫（当前保留行，无定期 sweep）
- 会话吊销与并发登录的极端竞态
- 正式镜像 `saopanel:formal-latest` 仍缺失
