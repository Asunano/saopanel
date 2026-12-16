# P13：UFW / iptables 双后端与切换计划

> 状态：仅计划。目标：能查看、管理、切换 UFW 与 iptables，且不破坏 Docker 规则。

## 1. 为什么当前无法管理

当前实际实现：

- 可写后端只有 **ufw**：
  - `internal/firewall/backend.go` 只执行 `ufw status/allow/deny/delete`
  - `internal/firewall/apply.go` 只生成 `ufw` argv
- iptables / nft / firewalld 只被检测，不提供写操作
- 生产 `23.94.128.9`：
  - `ufw` 未安装
  - `iptables` 存在 Docker 链（DOCKER、DOCKER-USER 等）
  - `nft` 未安装
  - `netfilter-persistent`/`iptables` systemd 非 active

所以 UI 只能显示“未确认到可写的 ufw”，规则页不可用。

## 2. 关键事实

UFW 本身就是 iptables 的前端：

```text
ufw allow ...  -> 写入 iptables 规则
ufw enable     -> 接管/加载自己的规则集
```

因此不能把两者当两个独立防火墙同时编辑。

必须定义“当前生效的写后端”：

```text
auto | ufw | iptables
```

### auto 推荐规则

1. UFW installed && enabled/active：
   - 生效后端 = ufw
   - iptables 只读，显示 Docker 链与 UFW 生成链
2. UFW 未启用，iptables 有持久化规则/服务：
   - 生效后端 = iptables
3. 两者都不活跃：
   - `protection=inactive`
   - 只允许查看；启用任一方必须显式确认
4. 两者都活跃：
   - 不自动判断
   - UI 红色冲突提示，要求管理员选择并执行切换流程

## 3. 规则模型

统一规则：

```text
action: allow|deny
proto: tcp|udp
port: 1..65535
source: CIDR / any
comment: saopanel:<16 hex>
```

后端适配：

### UFW

- 已有 `ufw status numbered` 解析
- 已有 comment marker
- 删除按编号 + marker 二次确认

### iptables

- 规则只能操作 `INPUT` 链（可扩展 `DOCKER-USER` 只读）
- 写入：

```text
iptables -I INPUT 1 -p tcp --dport 8090 -s 0.0.0.0/0 \
  -m comment --comment saopanel:<id> -j ACCEPT
```

- 删除：
  - 先 `iptables -S INPUT` 按 comment 找到唯一规则
  - 再 `iptables -D INPUT <rule>`；不使用易错的规则编号
- 永久化：
  - 优先 `netfilter-persistent save`
  - 或 `iptables-save > /etc/iptables/rules.v4`
  - 无持久化工具时标记“重启丢失”，不假装已保存
- 绝不：
  - `iptables -F`
  - 删除 DOCKER/DOCKER-USER 链
  - 修改 `nat`/`filter` 非 INPUT/DOCKER-USER 规则
- IPv6：第一阶段只 IPv4；ip6tables 单独标记 unsupported

## 4. 切换流程

切换是高风险操作，不能一键静默执行。

### 4.1 UFW → iptables

1. 快照：
   - `ufw status numbered`
   - `iptables-save`
   - 当前 SSH 端口/管理端口
2. 预检：
   - iptables 是否可写
   - 持久化工具
   - Docker 链存在
3. 生成转换计划：
   - 只转换 `saopanel:` 标记的 UFW 规则
   - 非标记规则列出，不自动迁移
4. typed confirm + 60 秒 SSH guard
5. `ufw disable`
6. 写入 iptables INPUT 规则
7. 保存持久化规则
8. SSH 探活
9. 失败回滚：
   - 恢复 `iptables-save` 快照
   - 重新启用 UFW
   - 保留审计记录

### 4.2 iptables → UFW

1. 快照 iptables
2. 只导入 `saopanel:` 标记规则
3. 预检端口/重复规则
4. typed confirm
5. `ufw allow/deny`
6. `ufw enable`
7. SSH 探活
8. 失败回滚：`ufw disable` + `iptables-restore` 快照

### 4.3 切换不允许

- 自动删除 Docker 规则
- 自动 flush 全部规则
- 在 SSH 端口未知时切换
- 无快照切换

## 5. UI

安全 → 防火墙：

```text
当前生效：UFW / iptables / 未启用 / 冲突
[查看规则] [切换后端]
```

状态卡：

- UFW：已安装/启用/active/binary
- iptables：已安装/持久化/active/Docker 链数量
- 两者同时活跃：红色冲突

规则页：

- 后端选择（只读显示当前）
- 规则表：action/proto/port/source/comment/created
- 新增、删除
- 只显示面板 marker 规则
- iptables 页面额外显示 Docker 链只读摘要

切换对话框：

- 选择目标后端
- 显示将迁移/跳过的规则
- 显示持久化方式
- 显示“会短暂影响防火墙”
- 输入目标后端名确认
- 60 秒 SSH guard

## 6. 后端设计

```go
type Backend interface {
    Inspect(ctx) (Status, error)
    List(ctx) ([]ManagedRule, error)
    Add(ctx, Rule) error
    Delete(ctx, id, number) error
    Save(ctx) error
}
```

- `ufwBackend`
- `iptablesBackend`
- `Manager` 持有 active backend，按配置/auto 选择
- `firewall_settings` 持久化：

```json
{"mode":"auto|ufw|iptables","effective":"ufw"}
```

或 panel.yaml 配置；推荐面板设置 + 审计。

## 7. 安全

- 只写 `INPUT`（以及受控的 `DOCKER-USER`）
- 不删除 Docker 创建的链
- 规则必须带 `saopanel:` marker
- 删除前二次检查 marker 和唯一性
- SSH guard：切换/新增拒绝规则前检查管理端口
- 快照 + 回滚
- typed confirm
- 审计
- 非 root 拒绝
- 无持久化工具时明确 warning

## 8. 分阶段

### P13-1 只读双后端

- status 返回 UFW/iptables 完整状态
- 规则列表只读
- 不再因 ufw 缺失显示“无法管理”
- 先解决“看不了”

### P13-2 iptables 写

- INPUT 规则增删
- marker
- 持久化
- 单测 + 隔离 netns E2E

### P13-3 设置与切换

- mode auto/ufw/iptables
- 切换预检/快照/回滚
- SSH guard

### P13-4 UI

- 后端卡
- 规则页
- 切换对话框

## 9. 验收

- 生产无 ufw、有 iptables + Docker：能查看 iptables 状态
- 两者都装：能看到冲突，不自动选择
- 选择 iptables：新增/删除只影响 INPUT marker 规则
- 选择 ufw：原有 ufw 流程不回退
- 切换：快照、typed confirm、SSH 探活、失败回滚
- Docker 链和现有容器网络不被破坏
- 重启后规则按持久化工具恢复
- 无持久化工具时明确提示
- 不允许 `iptables -F`

## 10. 当前生产建议

生产 `23.94.128.9` 没有 ufw，只有 iptables/Docker 链。

在 P13 完成前：

- 不要安装/启用 ufw（会接管 iptables，可能影响 Docker）
- 当前只能通过宿主机 `iptables -S`/`iptables-save` 查看
- 不要直接 flush iptables

如果只需要先把“查看”做出来，可以先做 P13-1；管理和切换需要 P13-2/P13-3。
