# 账户 API Key 生产测试

> 2026-12-10。生产 `23.94.128.9`，版本 `0.2.2-dev`。
> 本文档不记录 key 明文。

## Key 属性（从生产 DB `sp_api_keys` 读取）

```text
name=测试
kid_prefix=pk_-cPbiqFWa
role=admin
scopes=["destructive"]
enabled=active
```

## 修复的问题

生产开启 entrance gate 时，API Key 请求先被 gate 拦截：

```text
GET /api/nodes  Bearer pk_... -> 404 gate
POST /mcp       Bearer pk_... -> 404 gate
```

已修复：gate 对 `Authorization: Bearer pk_...` 且路径 `/api...`/`/mcp` 放行到
auth 层；无 key/cookie-only 仍 404；无效 pk 401；HTML 根仍 gate。

## 生产验证

```text
GET /api/nodes with key -> 200 (node online)
GET /api/modules with key -> 200
POST /mcp initialize -> 200
POST /mcp tools/call files.read /etc/hostname -> 200
  content "debian-server\n"
POST /api/invoke files.read /etc/hostname -> 200
  content "debian-server\n"
GET /api/nodes without key -> 404 gate
GET /api/nodes with pk_invalid -> 401 invalid_api_key
GET / without key -> 404 gate
```

说明 admin + destructive scope 的账户 key 可以正常用于 API/MCP，并可读取
root 文件；gate 仍保护浏览器入口。

## 说明

- API Key 明文只在用户提供时使用，测试文档和响应不落 key。
- 写操作仍需 approval；本次只验证读 + auth/gate。
