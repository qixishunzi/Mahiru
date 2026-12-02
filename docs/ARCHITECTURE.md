<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 架构

## 总览

```
浏览器 / Telegram
      │
┌─────▼──────────── Mahiru Panel（单个二进制） ────────────┐
│ Gin：/api/v1（管理 / 用户）、/sub/*、/api/agent/v1、前端  │
│ 领域模块 → 编译器（Xray / 转发 / Nginx / WireGuard）      │
│ desired.Builder → config_revisions（版本 + 摘要）         │
│ agenthub（WebSocket，HTTP 轮询兜底）· 调度器 · 事件总线   │
│ GORM → SQLite（WAL）或 PostgreSQL                          │
└─────▲─────────────────────────────────────────────────────┘
      │ Agent 主动连接（WSS / HTTPS）
┌─────┴──────────── Mahiru Agent（每台服务器） ─────────────┐
│ 连接 · 状态应用 · 内嵌 Xray + limiter · 转发引擎           │
│ 健康检查 · 流量采集 + Spool · 访问守卫 · 指标 · 任务白名单 │
└───────────────────────────────────────────────────────────┘
```

## 原则

| 原则 | 做法 |
| --- | --- |
| 模块化单体 | 一个面板进程，`internal/*` 按领域分包，不依赖外部中间件 |
| 期望状态 | 面板只存期望状态，Agent 回报实际状态，用 `revision + sha256 摘要` 对比 |
| 先校验再应用 | 面板校验 → Agent 用内嵌 Xray 校验 → 端口检查 → 快照 → 应用 → 验证 → 失败回滚 |
| 离线可用 | Agent 保存最后生效的配置和访问权限，面板离线时照常服务 |
| 能力如实 | `internal/protocol` 能力注册表决定前端能选什么，不支持的组合不出现 |
| 不造轮子 | 协议交给 Xray（Mahiru 分支，只加了准入 / 整形钩子）；ACME 用 lego；TOTP 用 pquerna/otp |

## 面板模块

| 包 | 作用 |
| --- | --- |
| `panel` | 启动：配置 → 数据库 → 迁移 → 密钥 → 装配模块 → 路由 → 调度器 → 优雅关闭 |
| `config` | `panel.yaml` + `MAHIRU_*` 环境变量 |
| `httpx` / `crud` / `deps` | 统一响应和错误、通用 CRUD、模块共享依赖 |
| `auth` / `admin` / `captcha` | 密码（Argon2id）、会话、CSRF、TOTP、RBAC、API Token、登录限流、Turnstile |
| `agenthub` | Agent 注册、连接、消息分发、下发期望状态和任务、接收流量 |
| `agentaddr` | 切换 Agent 通信地址；该地址上只放行 Agent 接口 |
| `desired` | 为每台服务器生成期望状态 Bundle（去抖 500ms） |
| `core` | 把 Mahiru 模型编译成 Xray JSON |
| `protocol` | 协议能力注册表、参数 Schema、组合校验、分享链接 |
| `topology` | 转发链校验、逐跳编译、分阶段部署和回滚 |
| `routing` / `routingapi` | 路由策略合并、优先级、冲突检测、命中模拟 |
| `access` | 计算用户当前可用的权益、到期和流量额度 |
| `traffic` | 流量批次去重入账、倍率计费、聚合 |
| `trafficmonitor` | 流量监听（用户连了哪些目标） |
| `subscription` / `subtemplate` / `nodespec` | 订阅生成（Mihomo / sing-box / Surge 等）和模板 |
| `update` | 在线更新面板和 Agent |
| `hostguard` | 订阅地址上只提供订阅（开了用户入口时加用户中心），面板返回 404 |
| `mcp` | 可选的 MCP 接口 |
| 其他 | `server`、`node`、`inbound`、`outbound`、`external`、`forward`、`network`、`warp`、`portalloc`、`dns`、`certificate`、`tlspin`、`nginx`、`geodata`、`user`、`usercenter`、`plan`、`ruleset`、`monitor`、`speedtest`、`notification`、`telegram`、`backup`、`audit`、`settings`、`events` |

通用库在 `pkg/`：`id`、`ratio`、`redact`、`safehttp`、`safepath`、`secret`、`ratelimit`。

## Agent

独立仓库 [Mahiru-Agent](https://github.com/qixishunzi/Mahiru-Agent)，面板通过 `go.mod` 依赖它。

| 包 | 作用 |
| --- | --- |
| `agentproto` | 面板和 Agent 之间唯一的契约：消息、Bundle、任务、规格类型 |
| `agent` | 连接、状态应用、访问守卫、流量 Spool、指标、任务、面板地址切换 |
| `agent/xrayrt` | 进程内运行 Xray：校验、启动、热增删用户、读计数器 |
| `agent/limiter` | 挂在 Xray 分支的准入钩子上：限速、限连接、限设备、流量额度、即时断开 |
| `agent/trafficmon` | 流量监听记录 |
| `forward/engine` | 用户态 TCP / UDP 转发 |
| `balancer` | 负载均衡和健康状态机（面板模拟、Agent 执行共用） |

细节见 [AGENT.md](AGENT.md)。

## 关键流程

### 改配置 → 生效

1. 管理员改资源，同一事务写数据库和审计日志。
2. 模块调用 `desired.Invalidate(服务器…)`。
3. 去抖 500ms 后重新生成 Bundle；摘要变了才写新的 `config_revisions`。
4. 在线的 Agent 立即收到 `desired_state`；离线的重连时按 revision 补发。
5. Agent 回报 `state_report`，失败会标记并告警。

只改流量额度、限速时发 `access_update`，不产生新 revision，也不重启。

### 转发链部署

状态：`draft → validated → pending → deploying → active`，失败时 `partial_failed → rolling_back`。

先建新路径，所有服务器成功后再切流量，最后清旧路径。任一台失败，已成功的回滚到原 revision。

### 流量入账

Agent 采集增量 → 写本地 Spool → 发 `traffic_batch{batch_id, seq}` → 面板单事务入账、扣额度、聚合 → 回 `ack`。重复批次只回 `ack`，不重复记账。

## 存储

- 默认 SQLite（纯 Go，WAL、`foreign_keys=ON`），单写多读。
- 可选 PostgreSQL，同一套 GORM 模型。
- 指标和流量按小时 / 天聚合，旧明细定期清理。

## 通信安全

- Agent 只出站连面板，服务器不用开管理端口。
- 一次性注册令牌（默认 30 分钟，只存哈希）换服务器凭据（只存哈希），可轮换。
- 自签名模式下 Agent 只信任证书指纹。
- 证书私钥、凭据只走 TLS，Agent 本地 0600 保存。

## 前端

Vue 3 + TypeScript（strict）+ Vite + Pinia + Vue Router + Naive UI + Tailwind CSS + ECharts + Vue Flow + vue-i18n。构建产物嵌入面板，生产环境不需要 Node.js。

- 管理后台 `/admin/*`、用户中心 `/user/*`，各自独立登录。
- 侧边栏 11 项：概览、服务器、节点、转发、用户、流量监听、套餐、订阅、证书与域名、日志、系统（`web/src/layouts/nav.ts`）。其余功能是页内标签。
- 详情、新建、编辑优先用弹窗或抽屉。旧地址在 `web/src/router/legacy.ts` 重定向。

## 依赖

| 依赖 | 用途 | 许可证 |
| --- | --- | --- |
| gin | HTTP | MIT |
| gorm + glebarez/sqlite + driver/postgres | ORM / 数据库 | MIT / BSD-3 |
| coder/websocket | WebSocket | ISC |
| golang.org/x/crypto | Argon2id | BSD-3 |
| pquerna/otp | TOTP | Apache-2.0 |
| go-acme/lego/v4 | ACME | MIT |
| yaml.v3 | YAML | MIT / Apache-2.0 |
| Vue 生态、Naive UI、ECharts、Tailwind | 前端 | MIT / Apache-2.0 |
| Xray-core Mahiru 分支（内嵌于 Agent） | 代理内核 | MPL-2.0 |
