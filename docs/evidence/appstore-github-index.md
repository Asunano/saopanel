# 应用商店改用 GitHub 签名索引

> 2026-12-11。生产 `23.94.128.9`。

## 结果

已不再使用本地 loopback 索引服务；应用商店索引改为 GitHub + jsDelivr：

```text
https://cdn.jsdelivr.net/gh/Asunano/saopanel-apps@master/index.json
```

签名公钥：

```text
E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o=
```

Agent 状态：

```text
GET /v1/apps/index -> 200
configured=true
mode=signed
source=https://cdn.jsdelivr.net/gh/Asunano/saopanel-apps@master/index.json
manifest_count=11
cached=true
last_error=""
```

应用商店不再显示“签名索引尚未配置”。

## GitHub 内容

仓库 `Asunano/saopanel-apps` 根目录新增：

```text
index.json
index.json.sig
mariadb.yaml
memcached.yaml
nginx.yaml
node24.yaml
openresty.yaml
php-fpm.yaml
php84-fpm.yaml
php85-fpm.yaml
phpmyadmin.yaml
postgresql.yaml
redis.yaml
```

索引格式：

```json
{
  "version": 1,
  "generated_at": "...",
  "apps": [
    {"id":"nginx","manifest":"nginx.yaml","sha256":"..."}
  ]
}
```

签名使用 `/root/appstore-signing/appstore-index.key`，公钥与 agent 配置一致。

GitHub commit：

```text
b96633b4fceb35af1c6cc0c170f7f4ab10d8cf31
```

> 注意：`raw.githubusercontent.com` 在提交后仍返回旧缓存；`cdn.jsdelivr.net` 已返回新版本。
> 因此 URL 使用 jsDelivr，而不是 raw。

## Agent 配置

```text
/etc/systemd/system/saopanel-agent.service.d/appstore.conf
SAOPANEL_APPSTORE_INDEX_URL=https://cdn.jsdelivr.net/gh/Asunano/saopanel-apps@master/index.json
SAOPANEL_APPSTORE_INDEX_PUBKEY=E6oDf...
```

本地索引服务：

```text
saopanel-appstore-index.service  已 disable/remove
/opt/saopanel/share/appstore-index 已删除
```

Agent 仍有本地 verified cache，但 source 已指向 GitHub；以后刷新从 GitHub 拉取。

## 更新流程

1. 更新 GitHub 根目录的 manifests。
2. 本地或签名机生成 `index.json`，每个 manifest 的 SHA256 更新。
3. `sign-index.sh` 重新生成 `index.json.sig`。
4. 提交到 `Asunano/saopanel-apps` master。
5. 应用商店点“刷新索引”；jsDelivr 会更新。
6. 若 CDN 未刷新，等待缓存或使用带版本号的 jsDelivr URL。

## 注意

- 私钥仍只在 `/root/appstore-signing`，没有进入 GitHub/agent。
- 当前 URL 依赖 GitHub/jsDelivr 网络；断网时 agent 继续用最后已验证缓存和本地 manifests。
- 未用管理员密码+2FA 做浏览器点击验收；agent API 状态已确认 signed。

## 验证

```text
curl jsDelivr index.json -> 200, 1388 bytes
curl jsDelivr index.json.sig -> 200, 88 bytes
curl jsDelivr nginx.yaml -> 200
agent /v1/apps/index -> mode=signed
```
