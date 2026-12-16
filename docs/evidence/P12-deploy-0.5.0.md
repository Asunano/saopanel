# P12 Docker 项目备份与迁移部署 0.5.0-dev

> 2026-12-12。生产 `23.94.128.9`。

## 已实现

### Compose 项目备份包

- 导出 `compose.yaml`、`.env`、override
- 导出服务镜像，按 image ID/digest 去重
- 本地命名卷 tar.gz
- 项目相对 bind
- manifest + SHA256 + warnings + unsupported
- 可选密码加密：Argon2id + AES-256-GCM 分块，`.tar.gz.enc`
- 导出默认停止项目，发布后重启；可关闭 stop 但标记不一致
- 归档下载支持 `.tar.gz` / `.tar.gz.enc`

### 导入/恢复

- 分片上传、会话状态、取消
- tar 安全校验：路径穿越、symlink/hardlink、设备、setuid
- manifest / 文件 SHA256
- 架构检查
- 镜像 `docker load`，不需要拉取 registry
- 本地卷恢复、相对 bind 恢复
- 端口冲突结构化预检；`port_overrides` 改写 compose 端口
- UID/GID 默认原样，可全局/按项覆盖
- 项目重名、卷冲突、bind 冲突不覆盖
- 可选 `compose up -d`
- 失败回滚只删除本次创建项

### 普通容器

- 新增 raw inspect 备份投影
- 从普通容器生成临时 Compose 项目
- 镜像 + 命名卷 + 相对 bind + 配置
- 停止容器后导出，发布后重启
- 输出到 `/opt/saopanel/docker/backups/containers/<name>/`
- 导入复用 Compose 项目恢复路径，`container_name` 保留

### UI

- Compose 项目导出（密码/stop）
- 项目导入：上传、进度、密码、manifest 预览、冲突、端口改配、随机端口、UID/GID
- 普通容器下拉菜单“备份容器”
- `.tar.gz.enc` 下载

## 验证

```text
go test ./... -count=1        PASS（85 ok）
lintarch                      0 violations
check-openapi                 PASS
web typecheck/lint            PASS
web tests                     381/381 PASS
web build                     PASS
```

生产：

```text
saopanel       0.5.0-dev
saopanel-agent 0.5.0-dev
/healthz 200
nodes_online=1
saopanel active
saopanel-agent active
docker active
```

备份：

```text
/root/deploy-p12-backup-20261212-220048/
```

## 当前限制

- 导出/恢复仍是同步调用（30/40 分钟预算），没有 202 job、百分比进度或恢复取消。
- 单个镜像仍受现有 4 GiB 镜像归档上限约束；项目归档本身无产品大小上限，受磁盘余量保护。
- Compose 的 build 服务、external 网络/卷、绝对 bind、匿名卷等部分字段仍标记 unsupported 或需人工处理。
- 普通容器备份通过生成 Compose 项目恢复，原容器会变成 Compose 管理的容器；不包含可写层/运行状态。
- 未做浏览器真实上传/下载 E2E；生产 Docker 当前无容器/项目，只有 API/单元/契约验证。
- 未提交工作树，未生成 formal 镜像。

## 证据

```text
docs/evidence/P12-export-bundle.md
docs/evidence/P12-import-backend.md
docs/evidence/P12-export-encrypt.md
docs/evidence/P12-restore-options.md
docs/evidence/P12-container-export.md
docs/evidence/P12-ui-options.md
docs/evidence/P12-container-ui.md
```
