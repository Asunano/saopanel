# P11 部署：Docker 分类存储 + Compose 创建

> 2026-12-11。生产 `23.94.128.9`，版本 `0.4.0-dev`，commit `9d4a759-dirty`。
> 开发期，不保留旧路径兼容。

## 1. 代码

- Compose 默认根：`/opt/saopanel/docker/compose/<project>`
- Docker data-root：`/opt/saopanel/docker/data`
- 单容器 bind 根：`/opt/saopanel/docker/binds/<container>`
- Compose 备份：`/opt/saopanel/docker/backups/compose`
- 新建容器双栏：左栏创建方式，右栏只渲染当前方式（单容器/Compose）
- Compose 支持项目名、默认/自定义目录、YAML、`.env`、pull
- pull 失败不执行 up
- 自定义 Compose 目录持久化（`0044_docker_compose_projects.sql`）
- 自定义目录安全校验；删除不再 `RemoveAll`，只删面板文件后 `rmdir`
- 单容器 `bind_root` / 相对 bind 解析，无 bind 不创建目录

## 2. data-root 迁移

迁移脚本：

```text
/root/migrate-docker-data-root.sh --execute
```

结果：

```text
source      : /var/lib/docker
data-root   : /opt/saopanel/docker/data
DockerRootDir=/opt/saopanel/docker/data
containers  : 0 -> 0
images      : 0 -> 0
volumes     : 0 -> 0
```

daemon.json：

```json
{"data-root": "/opt/saopanel/docker/data"}
```

旧 `/var/lib/docker` 保留只读，未删除；迁移前备份：

```text
/root/deploy-p11-backup-20261211-230506/
/opt/saopanel/docker/backups/daemon-json-pre-migration.20261211T150644Z.json
```

路径布局：

```text
drwx--x--x /opt/saopanel/docker
drwx------ /opt/saopanel/docker/data
drwx------ /opt/saopanel/docker/compose
drwxr-xr-x /opt/saopanel/docker/binds
drwx------ /opt/saopanel/docker/backups
```

## 3. 生产验证

```text
/healthz 200
version=0.4.0-dev
nodes_online=1
saopanel active
saopanel-agent active
docker active

GET /v1/compose/storage -> 200
{
 docker_root: /opt/saopanel/docker,
 data_root: /opt/saopanel/docker/data,
 compose_root: /opt/saopanel/docker/compose,
 bind_root: /opt/saopanel/docker/binds,
 backup_root: /opt/saopanel/docker/backups/compose
}

GET /v1/compose -> 200 projects=[]
GET /v1/docker/status -> 200
GET /v1/apps/index -> 200 mode=signed manifest_count=11

panel schema 0052_docker_registries.sql
node schema 0044_docker_compose_projects.sql
```

## 4. 测试

```text
go test ./... -count=1        PASS（84 ok）
lintarch                      0 violations
web typecheck/lint/build      PASS
web tests                     360/360 PASS
tests/docker-data-root-test.sh 91 PASS / 0 FAIL
```

## 5. 注意事项

- 未做管理员密码+2FA 的浏览器点击验收；UI 构建已部署。
- 生产 Docker 当前无容器/镜像，真实 Compose 创建未在生产 API 上执行（需要交互式审批）。
- 旧 `/var/lib/docker` 保留一个验收周期后再删。
- Compose UI 的 storage/custom dir/pull 契约由单元和 web 测试覆盖。
- 工作区未提交，版本 dirty dev。

## 6. 相关证据

- docs/evidence/P11-backend-compose.md
- docs/evidence/P11-backend-single-bind.md
- docs/evidence/P11-docker-data-root.md
- docs/evidence/P11-data-root-fix.md
- docs/evidence/P11-compose-dir-fix.md
- docs/evidence/P11-ui-create-shell.md
- docs/evidence/P11-ui-compose-form.md
- docs/evidence/P11-ui-integration.md
- docs/evidence/P11-backend-review.md
