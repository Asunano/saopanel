# Compose 默认项目名部署 0.4.2-dev

> 2026-12-12。生产 `23.94.128.9`。

## 行为

项目名留空时按顺序解析：

1. 显式输入的项目名（最高优先级）
2. compose.yaml 顶层 `name:`
3. 首个 service 名
4. 都没有 → 明确校验错误，不静默编造

保存请求、默认项目目录和 UI 预览都使用解析后的名字，不会发送空项目名。

错误映射也已修正：

```text
旧：docker_compose_invalid -> Compose 项目名无效
新：docker_compose_invalid -> Compose 配置无效
```

因此 `cap_add` 等服务配置错误不再被误显示成项目名错误。

## 保留安全策略

`cap_add`、`privileged`、host network、`devices`、docker.sock 仍由 agent 拒绝。
本次没有放宽；3x-ui 若依赖 `cap_add`，需要另行决定是否支持。

## 部署

```text
saopanel 0.4.2-dev
```

备份：

```text
/root/deploy-042-backup-20261212-102030/
```

## 验证

```text
web typecheck          PASS
web lint               0 violations
web tests              363/363 PASS
web build              PASS
/healthz 200
```

## 注意

- 未做浏览器 UI 点击验收；前端契约和构建已通过。
- 生产 agent 仍为 0.4.1-dev，前后端 API 兼容；本次只改前端/错误文案。
- 工作区未提交。
