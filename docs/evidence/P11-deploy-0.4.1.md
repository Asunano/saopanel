# P11 最终部署 0.4.1-dev

> 2026-12-11。生产 `23.94.128.9`。

## 版本

```text
saopanel       0.4.1-dev
saopanel-agent 0.4.1-dev
commit         9d4a759-dirty
```

备份：

```text
/root/deploy-p11-final-20261211-234733/
/root/deploy-p11-backup-20261211-230506/
```

## 生产状态

```text
/healthz 200
nodes_online=1
saopanel active
saopanel-agent active
docker active

DockerRootDir=/opt/saopanel/docker/data
containers=0 images=0 volumes=0
Docker Compose version v2.24.7

panel schema 0052_docker_registries.sql
node schema 0044_docker_compose_projects.sql
```

Agent API：

```text
/v1/compose/storage 200
{
  docker_root: /opt/saopanel/docker,
  data_root: /opt/saopanel/docker/data,
  compose_root: /opt/saopanel/docker/compose,
  bind_root: /opt/saopanel/docker/binds,
  backup_root: /opt/saopanel/docker/backups/compose
}
/v1/compose 200 projects=[]
/v1/docker/status 200
/v1/apps/index 200 signed
```

## 目录

```text
/opt/saopanel/docker/                0711 root:root
  data/                              0700
  compose/                           0700
  binds/                             0755
  backups/                           0700
  backups/compose/                   0700
```

旧 `/opt/saopanel/compose` 不存在；旧 `/var/lib/docker` 保留用于回滚，Docker 已不再使用它。

## Compose 运行时

生产已安装：

```text
/usr/local/lib/docker/cli-plugins/docker-compose
Docker Compose version v2.24.7
```

此前 P11 验收发现的 R3（生产缺少 Compose CLI）已解除。

真实 CLI E2E：

```text
busybox compose up -> 容器启动
agent /v1/compose -> project p11e2e, services=[web], working_dir 新目录
compose down -> 容器/网络清理
busybox 测试镜像已删除
```

## 已修复的最终问题

- R1：`GET /v1/compose/storage` 已加入 route manifest + OpenAPI。
- R2：Compose 备份上限改为 8 MiB，错误文本和边界测试同步。
- Compose 自定义目录安全：系统树拒绝、空目录 adoption、删除只删面板文件后 rmdir。
- 单容器 `bind_root`：默认 `/opt/saopanel/docker/binds/<container>`，相对 bind 解析，无 bind 不建目录。
- 双栏新建容器：右侧只渲染当前方式，不同时显示两套表单。

## 验证

```text
go test ./... -count=1        PASS（84 ok / 0 fail）
lintarch                      0 violations
sh scripts/check-openapi      PASS
web typecheck/lint/build      PASS
web tests                     360/360 PASS
tests/docker-data-root-test.sh 91 PASS / 0 FAIL
```

## 残余

- 管理员密码 + 2FA 登录/浏览器点击未做；仅确认登录页 200。
- 生产 Compose 创建通过 CLI + agent 列表 E2E；通过面板 UI 的创建/up 点击未做（需要会话）。
- 私有仓库 Compose 凭据注入未实现；公开 registry 示例不受影响。
- 旧 `/var/lib/docker` 保留只读验收周期，尚未删除。
- 工作区未提交，版本 dirty dev。
