# 应用商店签名索引启用

> 2026-12-11。生产 `23.94.128.9`，面板/agent `0.3.4-dev`。

## 配置

签名密钥沿用：

```text
/root/appstore-signing/appstore-index.key
/root/appstore-signing/appstore-index.pub.pem
/root/appstore-signing/sign-index.sh
```

公钥：

```text
E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o=
```

索引仓库：

```text
/opt/saopanel/share/appstore-index/
  index.json
  index.json.sig
  *.yaml  (11 个 manifest)
```

生成过程：

- 读取 `/opt/saopanel/share/manifests/*.yaml`
- 为每个 manifest 计算 SHA256
- 生成 version=1 的 `index.json`
- `sign-index.sh` 生成 `index.json.sig`
- openssl 验签通过

本地回环静态服务：

```text
systemd: saopanel-appstore-index.service
User/Group: saopanel
ExecStart: python3 -m http.server 18090 --bind 127.0.0.1 \
  --directory /opt/saopanel/share/appstore-index
URL: http://127.0.0.1:18090/index.json
```

只监听 `127.0.0.1`；agent 与 panel 同机，loopback HTTP 被 appstore index 规则允许。

Agent drop-in：

```text
/etc/systemd/system/saopanel-agent.service.d/appstore.conf
SAOPANEL_APPSTORE_INDEX_URL=http://127.0.0.1:18090/index.json
SAOPANEL_APPSTORE_INDEX_PUBKEY=E6oDf...
```

## 缓存

已生成一份经过验签的本地缓存：

```text
/opt/saopanel/state/appstore/index/current.json
/opt/saopanel/state/appstore/index/generations/<generation>/
  index.json
  index.json.sig
  manifests/*.yaml
```

agent 启动 `Load` 后状态：

```text
GET /v1/apps/index -> 200
 mode=signed
 source=http://127.0.0.1:18090/index.json
 generated_at=2026-12-11T07:20:50Z
 manifest_count=11
 cached=true
 last_error=
```

`/v1/apps/catalog` 返回签名索引中的 11 个应用。

## 组件状态

```text
saopanel-appstore-index.service  active
saopanel-agent                   active
```

## 后续更新

1. 更新 `/opt/saopanel/share/appstore-index` 的 manifests/index。
2. 重新执行 `sign-index.sh`。
3. 应用商店点“刷新索引”，或重启 agent。
4. 面板应显示“已签名”，不再显示“签名索引尚未配置”。

## 注意

- 当前 index 是本地 loopback 源，不依赖公网 HTTPS；跨主机时需改为 HTTPS。
- 私钥只保留在服务器 `/root/appstore-signing`，未进 agent。
- 未用管理员密码+2FA 做浏览器点击验收；agent API 状态已确认 signed。
