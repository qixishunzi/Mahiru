<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 网络与转发

## 两种链路

| 模式 | 做法 | 计费 |
| --- | --- | --- |
| 端口转发 `port_forward` | 每跳监听端口，转发 TCP/UDP 字节；不认识用户 | 不扣用户流量 |
| 代理链 `proxy_chain` | Xray 出站连下一台的内部入站（内部凭据） | 只在入口扣一次 |

可以组合：端口转发 → 代理入站（计费点）→ 代理链 → 落地。

节点的“连接地址”可以带端口（`1.2.3.4:12001`、`relay.example.com:443`、`[2001:db8::1]:8443`，或只写 `:12001`）。端口存为节点的公网端口 `nodes.port`，订阅和分享链接用它连接，适合在别处（其他面板、云厂商 NAT、自建转发）做好的中转；不写端口时用入站的监听端口。

## SOCKS5 节点分享

在「节点 → 全部节点 → 分享」选择有权使用该节点的用户，复制完整的 `socks5://用户名:密码@主机:端口` 地址。二维码使用同一地址。用户名与密码分别进行 URL 编码，链接包含凭据，请勿公开。旧链接中的凭据使用 Base64 编码，手动替换前缀无法转换凭据。更新后重新复制或刷新订阅即可，无需重建节点。订阅中的 URI 会保留节点名称。

## 外部节点与订阅

在「节点 → 外部节点与订阅」中，「外部订阅」每行显示一个订阅源及其同步状态、节点数。「外部节点」每行显示一个节点，可查看名称、协议、地址和归属订阅。两个列表切换时独立加载。

SOCKS5 节点在列表中显示为 `SOCKS5`，协议筛选框接受 `SOCKS5` 和 `socks`。面板接口和 Xray 出站配置使用内部协议标识 `socks`。已有节点无需重新导入。

只查看某个订阅的节点时，在订阅行的「更多」菜单选择「查看节点」。点击「清除筛选」可回到全部外部节点。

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
- 可复用的负载均衡策略在“转发 → 负载均衡”。转发链的边选了策略时，这一层转发规则用策略的算法、参数和健康检查；被转发链引用的策略不能删除。

## 服务端路由

- 作用域（从具体到通用）：`user_subaccount > user > plan > node > inbound > core_instance > server > global`。
- 界面只在服务器弹窗里编辑；其他作用域后端支持。
- 服务器的规则对这台服务器上的全部用户生效，不加用户条件。
- 动作“指定节点”（`{"type":"node","node_id":…}`）只需选节点，像“从节点创建出站”：保存规则时面板自动建好到该节点的出站。另一台受管服务器的节点建落地出站（内部链路凭据，命名“落地 → 节点”），外部节点建外部出站（“出口 → 节点”）。服务器作用域的出站只属于这台服务器，其他作用域的出站所有服务器可用。不能选同一台服务器上的节点。
- 快速添加里的“AI 分流”“流媒体分流”“TikTok 解锁”只弹出选择节点；“防止送中”（google、meta）和“测速分流”（category-speedtest）走本机 WARP，需先安装 WARP。
- 默认订阅模板单独提供「🎁 必应 / Rewards」代理组，并移除冗余的「Ⓜ️ Microsoft」代理组。订阅用户可以在客户端选择 `DIRECT`、`REJECT` 或任意节点。GitHub 仍匹配独立的 `🚀 节点选择` 组，其它微软服务使用主节点选择。
- 流量监听的网站类型按目标域名后缀识别，覆盖常见 AI、Google、微软、Apple、影音、社交、开发、CDN、游戏、广告和国内服务；目标为 URL、带端口或 IPv4/IPv6 时先规范化，无法提供域名的目标仍显示为“仅 IP”或“其他”。
- “屏蔽回国”“屏蔽内网”同时按域名（geosite cn / private）和 IP（geoip）匹配：客户端多半发域名，只按 IP 的规则看不到它们。
- 出站页“全部测试”从这台服务器测试它的全部出站（出站组、拒绝、DNS 除外）。
- “AI 分流”匹配 geosite：openai、anthropic、google-gemini、xai、perplexity、category-ai-!cn。
- “流媒体分流”匹配 geosite：netflix、disney、hbo、youtube、tiktok、primevideo、hulu、apple-tvplus、discoveryplus、dazn、spotify、twitch、bbc、abema、niconico、bahamut、viu、tvb、mytvsuper、kktv、litv。
- 这些 geosite 漏掉的服务域名另外加在规则里（`internal/sitelists`）：Claude 的 claude.site、ChatGPT 的 featuregates.org / statsigapi.net、Bing / Edge 里的 Copilot、Gemini Live、Prime Video 的区域接口（atv-ps*.amazon.com 等）、TikTok 的 ibytedtos.com / ibyteimg.com、YouTube 的 jnn-pa.googleapis.com。
- 新加的快速规则若有站点在已有的更宽规则里，放到那条规则前面：TikTok 之于流媒体；AI、流媒体之于防止送中（geosite google 含 Gemini 和 YouTube，meta 含 meta.ai）；流媒体之于测速分流（fast.com）。分析把顺序反了的标成“部分网站被抢先匹配”。
- 有按 IP 匹配的规则（IP、GeoIP、IP 规则集）时路由用 `IPIfNonMatch`：没有规则按域名命中时解析域名，再按 IP 规则匹配；否则 `AsIs`，不解析。
- 服务器的“负载均衡”是它的出站组（Xray balancer）：成员出站 + 策略（随机、轮询、最低延迟、最低负载、故障转移）+ 可选兜底出站（成员都不可用时使用），规则动作选这个出站组即可。除随机、轮询外都会为成员开启 observatory 探测。故障转移只能是两个出站（主用、备用）；出站组的成员不能是另一个出站组。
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
| 部分网站被抢先匹配 | 前面动作不同的规则的 geosite 含后面规则的一部分站点（google 含 Gemini、YouTube 等，见 `sitelists.Wider`） |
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
  - 可选其他服务器的受管节点、外部节点、出站、出站组或路由策略（仅子节点）。选择落地节点需要 `outbounds:write`，选择外部节点还需 `external:read`。

在「全部节点」的入口节点行打开「更多 → 落地 / 路由出站 → 落地节点」，将来源切到「外部节点」。可搜索节点名、订阅名或协议。列表包含管理员导入且已启用、未下线的外部节点。整个节点只能选一个出口，子节点模式可按顺序混选最多 20 个受管和外部节点。

面板在入口服务器上自动创建或复用对应的外部出站，按外部节点 ID 引用配置。订阅同步更新同一条节点记录后，重新生成配置时会使用新参数。无需将外部节点另行发布给用户。

## Xray 管理

服务器弹窗 → Xray → 配置：

- 服务控制：启动、停止、重启（任务 `core.start` / `core.stop` / `core.restart`）。停止后保持停止，新配置和 Agent 重启都不会让它运行。
- 指标统计（Xray `metrics`，`127.0.0.1:11111`）、gRPC（Xray `api`，`127.0.0.1:10085`），只监听本机；流量统计始终开启（用户流量靠它计）。需要 Agent 0.1.1。
- 日志级别。
- 自定义配置（`core_instances.overrides`）合并到生成的配置上：对象逐键合并，`null` 删除字段；`inbounds` / `outbounds` / `routing.balancers` 按 `tag` 合并（同 tag 合并进原有项，新 tag 加在后面）；`routing.rules` 放在生成的规则前面。用户流量统计的 `stats` / `policy` 开关合并后恢复。Xray 拒绝的配置由 Agent 回滚，错误显示在服务器的同步状态里。
- “生效配置”是合并后下发给 Agent 的完整配置（凭据已打码）。

## DNS

- 没有 DNS 策略时按服务器的 DNS 模式：自动（默认）——Agent 检测到系统解析返回 Fake-IP（198.18.0.0/15）或解析不通时改用直连 DoH，见 [AGENT.md](AGENT.md)；系统——不写 `dns` 段。DNS 页显示检测结果，可重新检测。
- 服务端：`dns_policies` 编译进 Xray。服务器地址支持 `udp://` `tcp://` `https://` `quic://` 和 `local`；Xray 没有 DNS over TLS，`tls://` 只能用于客户端 DNS。
- 默认服务器排在最前（Xray 按顺序查询）；规则指向 `local` 的域名用系统解析器。
- 可选：过期缓存先返回（`serveStale`）、并行查询、禁用回退、命中后不回退、读取系统 hosts、客户端子网（EDNS `clientIp`）。
- 服务器自身域名固定走 `bootstrap` 直连 DNS，防循环。
- 客户端 DNS 在订阅模板里配。
