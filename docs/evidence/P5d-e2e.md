# P5d 补充验收（2026-12-06）

## P5b JWT read-only：PASS

运行：

```text
BASE_URL=http://127.0.0.1:18123 HOST_PORT=18123 \
CONTAINER=p5b-jwt2 VOLUME=p5b-jwt2-root \
IMAGE=saopanel:p5b-jwt2 bash scripts/accept-p5b-jwt.sh
```

结果：

```text
PASS client_keys.json kid=pk_... mode=600 root:root
PASS JWT GET /v1/capabilities -> 200
PASS JWT POST /v1/redis/keys/x -> 403 scope_denied / read_only_client
PASS wrong aud -> 401 token_invalid
PASS expired -> 401 token_invalid
PASS static token GET -> 200; POST -> 405 (break-glass still routes)
PASS agent log carries no client_keys.json warning
PASS P5b client_keys.json + read-only JWT acceptance passed
```

注：此前失败是脚本只设置 `HOST_PORT`、未设置 `BASE_URL`，health 等错了端口。
本次显式设置 `BASE_URL` 后通过。

## 双节点 E2E：PASS

```text
PASS node 663317369530f600 inventory/processes
PASS node bda5b7410a7b0a93 inventory/processes
PASS nodes=2
```

同容器/同内核，不是主机隔离；跨主机 transport 仍未实现。

## P5a enrollment/reuse：PASS

见本轮 `accept-p5-security.sh` 输出；重放 enr_ -> 4401，重启 nct_ -> online。
