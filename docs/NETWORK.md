<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 网络与转发

## 两种链路

| 模式 | 做法 | 计费 |
| --- | --- | --- |
| 端口转发 `port_forward` | 每跳监听端口，转发 TCP/UDP 字节；不认识用户 | 不扣用户流量 |
| 代理链 `proxy_chain` | Xray 出站连下一台的内部入站（内部凭据） | 只在入口扣一次 |

可以组合：端口转发 → 代理入站（计费点）→ 代理链 → 落地。

节点的“连接地址”可以带端口（`1.2.3.4:12001`、`relay.example.com:443`、`[2001:db8::1]:8443`，或只写 `:12001`）。端口存为节点的公网端口 `nodes.port`，订阅和分享链接用它连接，适合在别处（其他面板、云厂商 NAT、自建转发）做好的中转；不写端口时用入站的监听端口。

## 转发引擎

在 Agent 里（Mahiru-Agent `forward/engine`）。

| 引擎 | 能力 |
| --- | --- |
| `userspace`（默认） | 负载均衡、TCP 健康检查、限速、连接上限、空闲超时、来源 ACL、PROXY Protocol v1/v2（显式开启）、流量配额 |
| `nftables` | 内核 DNAT，`nft -f` 原子替换；不支持限速、连接数、配额、ACL、健康检查、PROXY Protocol、回环目标 |

- `speed_limit_bps` 是比特/秒，上下行分别限。
- 配额 `quota_bytes` 用完，面板把规则撤下。
- 规则按差异热更新，没变的连接不断。
- Nginx 转发用 “Nginx → Stream”，不是转发引擎。

## 转发链

图存在 `forward_chains.graph`，版本存在 `resource_versions`。

```jsonc
{
  "nodes": [
    {"id":"n1","kind":"entry","members":[{"server_id":"srv_a"}]},
    {"id":"n2","kind":"relay","members":[{"server_id":"srv_b"},{"server_id":"srv_c","weight":2}]},
    {"id":"n3","kind":"exit","target":{"type":"node","node_id":"nod_x"}}
  ],
  "edges": [{"id":"e1","from":"n1","to":"n2","protocol":"both"},{"id":"e2","from":"n2","to":"n3"}],
  "options": {"health_check":{"kind":"tcp","interval_sec":10,"rise":2,"fall":3},"drain_sec":60}
}
```

- 节点：`entry` 入口、`relay` 中转、`exit` 出口（节点 / 入站 / 外部地址 / 外部节点）。
- 成员：服务器或服务器组。

校验（`topology.Validate`）：

1. ID 唯一、边有效、至少一个入口和出口。
2. 无环。
3. 入口都能到出口，其他节点都能从入口到达。
4. 资源存在，操作者有写权限。
5. 端口不冲突（TCP、UDP 分开）。
6. 边的协议（`tcp` / `udp` / `both`）出口必须支持；nftables 不能配限速、连接数、配额。
7. 地址族匹配，或私网地址在同一专线内。

编译：

- 每条边在起点的每台成员服务器上生成一条转发规则，目标是终点成员。
- 没设策略：单目标 `failover`，多目标 `weighted_round_robin`（界面显示“自动”）。

部署：

1. 新规则和旧规则并存（端口不同）。
2. 所有 Agent 应用成功后，节点地址切到新入口。
3. 等 `drain_sec`（默认 60 秒）后删旧规则。
4. 任一步失败：删新规则、重建服务器。

- 一台服务器的 Xray 配置和转发规则整体校验、整体应用，有一处失败链就在这台失败。

状态 `GET /forward-chains/{id}/status`：

- `hops` 每台服务器的规则状态；`edges` 每条边的目标健康。
- `latency_ms` 来自健康检查；`availability` 是当前健康占比，不是历史值。
- `loss_pct` 没测，为 `null`；离线服务器的旧数据不算。

## 负载均衡

代码：Mahiru-Agent `balancer`。13 种策略：

`round_robin` `weighted_round_robin` `random` `weighted_random` `least_conn` `lowest_latency` `failover` `consistent_hash` `source_hash` `most_remaining_traffic` `most_remaining_bandwidth` `reset_cycle` `score`

| 机制 | 规则 |
| --- | --- |
| 健康 | 连续 `fall` 次失败 → 不健康；连续 `rise` 次成功 → 健康 |
| 熔断 | 不健康后冷却 `cooldown_sec` |
| 迟滞 | 新目标好于 `hysteresis_pct` 才切（`lowest_latency` / `score`） |
| 评分 | 延迟、丢包、负载、剩余流量、剩余带宽、可用率、权重加权 |
| 探测 | TCP 建连、HTTP(S)、UDP、经本机 Xray 的真实代理请求；不用 ICMP 代替 |
| DNS 联动 | 健康变化时摘除 / 恢复 A/AAAA；至少慢一个 TTL |

- 已有 TCP 连接不保证无损迁移；维护模式只移走新连接。

## 服务端路由

- 作用域（从具体到通用）：`user_subaccount > user > plan > node > inbound > core_instance > server > global`。
- 界面只在服务器弹窗里编辑；其他作用域后端支持。
- 服务器的规则对这台服务器上的全部用户生效，不加用户条件。
- 动作“指定节点”（`{"type":"node","node_id":…}`）只需选节点，像“从节点创建出站”：保存规则时面板自动建好到该节点的出站。另一台受管服务器的节点建落地出站（内部链路凭据，命名“落地 → 节点”），外部节点建外部出站（“出口 → 节点”）。服务器作用域的出站只属于这台服务器，其他作用域的出站所有服务器可用。不能选同一台服务器上的节点。
- 快速添加里的“AI 分流”“流媒体分流”只弹出选择节点。
- 按域名 / GeoSite / 规则集 / 协议匹配的规则依赖嗅探：有这类规则时入站一律开启嗅探（不看节点的嗅探开关），客户端只发 IP 也能命中。按域名把流量送去其他服务器的规则还会让入站用嗅探到的域名替换目标（`routeOnly: false`），由出口服务器自己解析：客户端解析出的 IPv6 地址、或只有本机能用的解锁 DNS 地址在出口服务器上不可用。

编译顺序：

1. 作用域越具体越靠前。
2. 同作用域按 `priority`，再按 `id`。
3. `inherit=false` 截断后面更通用的规则。
4. `default_action` 最后。

匹配：

- 目的地条件（域名、IP、GeoIP、GeoSite、规则集）之间是“或”，其他类别之间是“与”。
- 同时有域名和 IP 的规则编译成两条同动作规则（Xray 单条规则内是“与”）。
- 非全局规则自动加身份约束（用户身份、节点身份或 `inboundTag`）。

| 检查 | 含义 |
| --- | --- |
| 遮蔽 | 后面的规则被前面的完全覆盖，永远不命中 |
| 冲突 | 匹配相同、动作不同 |
| 无效 | 引用不存在的出站 / 规则集，或 Xray 不支持的条件：拒绝保存 |
| 环路 | `via_outbound_id`、出站组、代理链成环：拒绝 |
| 模拟 | 给定用户、节点、目标、端口、网络，返回命中的规则和过程；GeoSite / GeoIP 用面板为 Agent 准备的 geosite.dat / geoip.dat 判定（与 Xray 相同的匹配），文件还没下载时显示无法判定 |

## 子节点与专属出口

- 同一入站下每个逻辑节点给用户单独凭据，身份 `u.<用户>.<节点>`，路由按身份选节点出站。
- 用户专属出口（`user_exit_bindings`，用户 > 用户组 > 套餐）注入为 user 规则；备用出口编译为 failover 组。
- `POST /nodes/{id}/exits`：
  - `scope=node` 改节点自己的出站（`clear` 恢复）。
  - `scope=sub` 每个目标建一个路由子节点。
  - 目标：其他服务器的落地节点（`landing_node_ids`，需 `outbounds:write`）、出站 / 出站组、路由策略（仅子节点）。

## DNS

- 服务端：`dns_policies` 编译进 Xray。
- 服务器自身域名固定走 `bootstrap` 直连 DNS，防循环。
- 客户端 DNS 在订阅模板里配。
