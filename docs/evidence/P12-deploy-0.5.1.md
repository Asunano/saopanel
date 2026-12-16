# P12 0.5.1-dev 部署

> 2026-12-13。生产 `23.94.128.9`。

## 版本

```text
saopanel       0.5.1-dev
saopanel-agent 0.5.1-dev
commit         9d4a759-dirty
built          2026-12-13T02:26:23Z
```

备份：

```text
/root/deploy-251-backup-20261213-102853/
```

## 生产检查

```text
/healthz 200
nodes_online=1
saopanel active
saopanel-agent active
docker active
login=/ga9CA6FidM/ 200
```

API：

```text
/v1/compose/storage 200
/v1/docker/backups/imports 405（GET，预期只接受 POST 初始化）
/v1/docker/backups/projects 404（无集合列表，预期）
DockerRootDir=/opt/saopanel/docker/data
Docker Compose v2.24.7
panel schema 0052
node schema 0044
```

## 说明

- 生产 Docker 当前 0 容器、0 镜像，未做真实项目导出/导入 E2E。
- 备份/导入功能由 P12 后端与 UI 构建进入 0.5.1。
- 未执行破坏性 Docker 操作，未清理旧 `/var/lib/docker`。
- 未提交工作树。
