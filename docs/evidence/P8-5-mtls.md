# P8-5 Agent API mTLS（备用数据面）

> 2026-12-06。范围：`panel -> agent` 数据面的 mTLS 直连；不包含 Relay-Panel、
> control anchor 切换和 UI。Tunnel 仍是主数据面，mTLS 是节点可选的备用/直连路径。
> 同日硬化：mTLS 与 tunnel 互斥、wildcard bind 的 advertise、启动期证书校验。

## 1. 结果

| 项 | 状态 | 落点 |
|---|---|---|
| agent 配置 `transport: loopback|mtls`、TLS 文件校验 | 完成 | `internal/config/agent_api.go`、`deploy/agent.config.example.yaml` |
| agent TLS listener：`ClientAuth=RequireAndVerifyClientCert`、TLS 1.2+ | 完成 | `internal/agentcore/api_tls.go`、`api_server.go` |
| loopback 仍只允许 loopback；mTLS 才允许非 loopback | 完成 | `checkAPIListen`/`checkAPIAddr` |
| `transport: mtls` 时 agent 不启动 tunnel client | 完成 | `cmd/agent/tunnel.go`（启动日志 `agent.api.transport=mtls`） |
| Hello/`APIAddr` 使用 `agent.api.advertise`（缺省用 bind 地址） | 完成 | `internal/agentcore/api_tls.go` `BaseURL()`、`cmd/agent/api.go` |
| 通配符 bind 必须配置 advertise，否则启动失败 | 完成 | `internal/config/agent_api.go`、`internal/agentcore/api_tls.go` |
| 证书/key/CA 启动校验：可读、keypair 匹配、CA pool 非空 | 完成 | `loadAPIServerKeyPair`/`loadAPIClientCA` |
| panel 拒绝把 `0.0.0.0/[::]` 作为持久化 node_api_addr | 完成 | `internal/core/nodehub/registry_addr.go` |
| panel `MTLSTransport`，`api_transport=mtls` 选中 | 完成 | `internal/bff/mtls.go`、`nodes.go` |
| panel 客户端 cert/key/CA 配置，首次 mTLS 调用才加载 | 完成 | `internal/config/nodes.go`、`internal/bff/mtls.go` |
| 地址校验：loopback 只 `http`，mTLS 只 `https`；无 `InsecureSkipVerify` | 完成 | `internal/bff/agentclient_target.go` |
| mTLS 节点不回退 loopback、不回退 tunnel | 完成 | `internal/bff/nodes.go`、`cmd/saopanel/bff_wire.go` |
| 证书签发/轮换/吊销 | 范围外 | 见 §5 |

## 2. 配置

Agent（`etc/agent/agent.yaml`，完整示例见 `deploy/agent.config.example.yaml`）：

```yaml
agent:
  api:
    enabled: true
    transport: loopback          # loopback | mtls
    listen: "127.0.0.1:7443"    # loopback 时必须是 127.0.0.1/::1/localhost
    token_file: /opt/saopanel/etc/agent/api.token
    # transport: mtls
    # listen: "0.0.0.0:7443"
    # advertise: node.example.com:7443   # 或 https://node.example.com:7443
    # cert_file: /opt/saopanel/etc/agent/api.crt
    # key_file: /opt/saopanel/etc/agent/api.key
    # client_ca_file: /opt/saopanel/etc/agent/panel-ca.crt
```

- `loopback` 且带 TLS 文件 → 启动失败（不静默忽略）。
- `mtls` 缺少任一文件 → 启动失败（不回退明文）。
- 未知 transport（包括 `tls`）→ 启动失败。
- `mtls` + `listen` 为 `0.0.0.0`/`[::]`/只写端口 → 必须配置 `advertise`，
  否则启动失败。`0.0.0.0:7443` 不是 panel 可拨号的目标。
- `advertise` 只影响 Hello/`APIAddr`，实际 bind 仍是 `listen`。
  - 可写 `host:port`（自动补 transport 的 scheme）或完整 URL；
  - scheme 必须匹配 transport：mTLS 必须 `https`，loopback 必须 `http`；
  - 不允许 path、query、fragment、userinfo；
  - loopback transport 的 advertise 仍必须是 loopback 主机；
  - 不允许通配符 host。
- 证书在 agent 启动时读取：文件不可读、cert/key 不匹配、CA 文件无可解析证书
  都会让 `NewAPIServer` 失败，agent 不启动。
- 证书签发、CRL/OCSP 不在 P8-5；P8-5 时替换证书文件后需重启对应进程（P8-6
  已改为 mtime/SIGHUP 热加载，无需重启，见
  `docs/evidence/P8-6-cert-reload-e2e.md`）。

Panel（`panel.yaml` 或环境变量）：

```yaml
nodes:
  mtls:
    cert_file: /opt/saopanel/state/secrets/panel-mtls.crt
    key_file: /opt/saopanel/state/secrets/panel-mtls.key
    ca_file: /opt/saopanel/state/secrets/agent-ca.crt
```

环境变量：`SAOPANEL_NODE_MTLS_CERT_FILE`、`KEY_FILE`、`CA_FILE`。
三个路径必须同时设置；未设置表示不配置 mTLS。证书在第一次调用
`api_transport=mtls` 节点时才从磁盘读取，因此没有 mTLS 节点的 panel 不需要
客户端证书。

## 3. 路由、认证与 tunnel 互斥

- 路由由节点行 `nodes.api_transport` 决定：
  - `loopback` → 原有 loopback HTTP；
  - `tunnel` → 原有 tunnel，未连接时 503，不回退 loopback；
  - `mtls` → `MTLSTransport`，只接受 `https://` 地址。
- `api_transport=mtls` 且 panel 未配置客户端证书 → 503 `agent_api_unavailable`，
  **不会**回退 loopback 或 tunnel。
- agent 在 `transport: mtls` 下不创建 tunnel client：tunnel proxy 只会向本机
  发 plaintext loopback HTTP，而 mTLS listener 要求受信客户端证书的 HTTPS。
  启动日志固定输出 `agent tunnel disabled reason=agent.api.transport=mtls`。
  `loopback` transport 仍按原逻辑启动 tunnel，且 proxy 目标使用实际 bind 的
  `LocalURL()`，不是 `advertise`（advertise 可能是本机不可回拨的 NAT/DNS）。
- Hello 的 `api_addr` 来自 `BaseURL()`：配置了 `advertise` 时原样使用，否则使用
  实际 bind 地址加 transport scheme。panel 的 `NormalizeAPIAddr` 只持久化
  loopback `http` 或任意非通配符 `https` origin，写入 `node_api_addrs`。
- mTLS 只是机器身份；每次 `/v1` 请求仍带原有的 static local-admin Bearer
  （或只读 panel 的 client JWT），写请求仍带 panel 签名的 `X-Approval-Token`。
  approval 绑定 NodeID/tool/body 的规则不变。
- 客户端证书校验开启，未设置 `InsecureSkipVerify`；服务端要求客户端证书链到
  `client_ca_file`，TLS 最低 1.2。

## 4. 测试与验证

```bash
umask 0022
go test ./internal/config ./internal/agentcore ./cmd/agent ./internal/bff ./cmd/saopanel -count=1
go test ./... -count=1
go run ./internal/tools/lintarch
go build ./...
```

结果（2026-12-06 硬化后重跑）：

- 定向 5 包（config/agentcore/cmd-agent/bff/cmd-saopanel）全通过；
- `go test ./... -count=1` 全通过；
- `lint-arch: 0 violation(s)`；
- `go build ./...` 无输出（通过）。

新增/更新测试覆盖：

- `internal/config/agent_api_test.go`：mTLS wildcard listen 无 advertise 必须
  加载失败；advertise 的 host:port/https 归一化；错误 scheme/path/query/
  userinfo/通配符 host 被拒绝；advertise 不改变 `listen`；loopback advertise
  只能是 loopback http。
- `internal/agentcore/api_advertise_test.go`：wildcard listen + advertise 真实
  绑定后 `BaseURL()` 报 `https://node.example.com:7443`，`Addr()`/`LocalURL()`
  仍是实际 bind；loopback advertise 报 http 且实际 bind 端口不变；非法
  advertise 启动失败。
- `internal/agentcore/api_tls_startup_test.go`：缺失 cert/key/CA、cert/key 不
  匹配、非 PEM、空 CA 均启动失败且错误指明字段/路径；匹配的 keypair 与非空
  CA 可启动。
- `cmd/agent/tunnel_test.go`：`agentTunnelOptions` 对 mTLS 返回 false；启动
  函数对 mTLS 不拨号（本地可达 panel endpoint 观察零握手）且输出禁用原因；
  loopback 仍启用 tunnel。
- `internal/agentcore/api_mtls_test.go`、`internal/bff/mtls_test.go`：原有
  mTLS 握手、客户端证书失败、BFF 不退避、Bearer/approval 测试保持通过。
- `internal/core/nodehub/registry_addr_test.go`：`https://0.0.0.0:7443` 与
  `https://[::]:7443` 不再被接受为 node_api_addr。

## 5. 范围外 / P8-6 输入

范围外（P8-5 不实现）：

- 证书签发、CA 管理、吊销/CRL/OCSP 不实现；P8-5 时 agent 启动时读取证书、
  panel 首次 mTLS 调用时读取客户端证书，替换文件后需要重启对应进程。**P8-6
  已补齐 mTLS 证书文件热加载**（mtime 或 SIGHUP，无需重启，见
  `docs/evidence/P8-6-cert-reload-e2e.md`）；CRL/OCSP 仍未实现。
- Relay-Panel、control anchor 切换、节点卡片 UI；`nodes.api_transport` 当前由
  数据库/后续管理面设置。
- 每节点不同的 panel 客户端证书；当前一个 panel 对所有 mTLS 节点使用同一客户端
  身份。

P8-6 / Direct TLS E2E 仍需输入/确认：

1. **证书 SAN**：panel 用 `node_api_addrs` 的 host 校验证书，节点证书必须包含
   `advertise` 使用的 DNS/IP；`advertise` 必须与 panel 实际拨号名一致。
2. **网络**：mTLS 需要 panel 能入站到节点的 advertised 端口；只出站节点继续走
   tunnel。防火墙/端口映射是部署输入。
3. **panel 客户端证书分发**：建议 0600、仅 panel 用户可读；同时部署签发节点
   client CA 的信任链。
4. **轮换流程**：谁签发、何时切换、旧证书保留窗口；P8-5 只保证替换后重启生效，
   P8-6 已补齐文件热加载与 CA 重叠窗口（`docs/ops/P8-rollout.md` §1.3），签发与
   保留窗口仍是部署输入。
5. **两主机/两容器 E2E**：节点 `transport: mtls` 后确认无 tunnel 拨号、无明文
   跨网、Hello 上报 advertise、panel 按 `api_transport=mtls` 直连成功；断开
   tunnel 不影响该节点，失败时 503 而不是回退。
6. **节点行设置**：E2E 需要把 `nodes.api_transport` 置为 `mtls` 并清理旧
   `node_api_addrs`（旧进程上报的 `http://127.0.0.1:7443` 不应继续使用）。
