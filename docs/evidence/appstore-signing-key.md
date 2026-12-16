# App Store 索引签名密钥

> 2026-12-07 在 `23.94.128.9` 生成。仅记录公钥；私钥未写入本文档或 Git。

## 用途

这是 **应用商店索引 `index.json` 的 Ed25519 分发签名密钥**，不是面板
approval key、不是节点 nct、也不是账户/auth.key。

agent 配置：

```text
SAOPANEL_APPSTORE_INDEX_URL=https://<host>/<path>/index.json
SAOPANEL_APPSTORE_INDEX_PUBKEY=E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o=
```

索引同路径需要：

```text
index.json
index.json.sig
```

`index.json.sig` 是 `index.json` **原始字节**的 Ed25519 签名，Base64 单行。

## 服务器文件

```text
/root/appstore-signing/          0700 root
  appstore-index.key             0600 root  私钥（PKCS#8 PEM）
  appstore-index.pub.pem         0644       公钥 PEM
  appstore-index.pub.b64         0644       32 字节原始公钥 Base64
  sign-index.sh                  0700       签名脚本
  index.json                     示例索引
  index.json.sig                 示例签名
```

公钥 Base64：

```text
E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o=
```

公钥文件 SHA-256：

```text
782db0c58b889d91a58bd2f3e63f416a3d34b6f8092d9965d7b89f505e826bbb  appstore-index.pub.b64
7bd841a9be1e2352fed303d59b0e4cf7fe13701b948b80e6fed99cfcd6607e71  appstore-index.pub.pem
```

## 签名

```bash
/root/appstore-signing/sign-index.sh /path/to/index.json
```

等价：

```bash
openssl pkeyutl -sign -rawin \
  -inkey /root/appstore-signing/appstore-index.key \
  -in index.json | openssl base64 -A > index.json.sig
```

验证：

```bash
openssl pkeyutl -verify -pubin \
  -inkey /root/appstore-signing/appstore-index.pub.pem \
  -rawin -in index.json -sigfile <(base64 -d index.json.sig)
```

索引格式：

```json
{
  "version": 1,
  "generated_at": "2026-12-07T00:00:00Z",
  "apps": [
    {
      "id": "nginx",
      "manifest": "nginx.yaml",
      "sha256": "<manifest 文件的 64 hex sha256>"
    }
  ]
}
```

## 配置 agent

systemd 方式：

```ini
[Service]
Environment=SAOPANEL_APPSTORE_INDEX_URL=https://apps.example.com/index.json
Environment=SAOPANEL_APPSTORE_INDEX_PUBKEY=E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o=
```

然后：

```bash
systemctl daemon-reload
systemctl restart saopanel-agent
```

在应用商店页面刷新索引，预期：

```text
mode=signed
manifest_count=<apps 数量>
last_error 为空
```

失败常见：

```text
appstore_index_config_invalid       URL/公钥未成对或公钥不是 32 字节
appstore_index_signature_invalid    .sig 不是 index.json 原始字节签名
appstore_index_invalid              JSON 格式/app id/manifest sha 不合法
appstore_manifest_checksum_mismatch manifest 文件与索引 sha 不一致
```

## 私钥保管

- 私钥只应在签名主机/离线保险柜；panel 和 agent 只需要公钥。
- 建议立即把 `appstore-index.key` 下载到离线介质，然后从 Web 服务器移除，
  只在发布签名时临时放回。
- 不要提交到 Git，不要发聊天，不要放进 `docs/`。
- 当前代码只支持一个 appstore 公钥，没有 key id/多公钥；轮换时必须先更新
  所有 agent 的 `SAOPANEL_APPSTORE_INDEX_PUBKEY`，再发布用新私钥签的索引。
  无重叠窗口，旧索引在新公钥下会验签失败。

## 未完成

- 尚未配置真实 `SAOPANEL_APPSTORE_INDEX_URL`（需要用户提供 HTTPS 索引地址）。
- 尚未生成正式应用清单/索引；示例索引只用于验签。

## 打包产物

### 完整签名包（含私钥）

```text
/root/appstore-signing-kit-20261207.tar.gz
sha256 98293cd1f2b7f723b0921221806d2558ff9ee4d818375e0b03bd5b7a0ab4ba2c
```

内容：

```text
appstore-signing-kit-20261207/
  appstore-index.key       0600
  appstore-index.pub.pem
  appstore-index.pub.b64
  sign-index.sh
  restore-check.sh
  README.txt
  SHA256SUMS
  examples/index.json
  examples/index.json.sig
```

已在服务器解包到临时目录并执行 `SHA256SUMS` 校验和
`restore-check.sh`，输出：

```text
OK: private key matches public key; signature verifies
```

### 仅公钥分发包（可公开）

```text
/root/appstore-public-20261207.tar.gz
sha256 9228640aed174027de58a0084a5911d8e342805609d5e0e64e5f55fe84ac180c
```

内容不含私钥：`appstore-index.pub.pem`、`appstore-index.pub.b64`、`README.txt`、`SHA256SUMS`。

下载：

```bash
scp root@23.94.128.9:/root/appstore-signing-kit-20261207.tar.gz ./ 
scp root@23.94.128.9:/root/appstore-public-20261207.tar.gz ./
```
