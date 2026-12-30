<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 接口

机器可读规范：`GET /api/openapi.json`（OpenAPI 3.1）。

## 约定

- 前缀：管理端 `/api/v1/admin`，用户端 `/api/v1/user`，公开 `/api/v1`，Agent `/api/agent/v1`，订阅 `/sub`（可配置）。
- JSON、UTF-8、`snake_case`，时间 RFC 3339（UTC），请求体 ≤ 8 MB。
- 流量与大小：整数字节。限速 `*_bps`：比特/秒。实时速率 `*_rate`：字节/秒。
- 成功：`{"data": …}`，分页另有 `"meta": {page, page_size, total}`；无内容 204。
- 失败：`{"error": {code, message, details?, references?}}`；500 只给 `{code, message, request_id}`。

| HTTP | code |
| --- | --- |
| 400 | `bad_request` `validation_failed`（`details: [{field, message}]`）`captcha_failed` |
| 401 | `unauthenticated` `totp_required` |
| 403 | `forbidden` `csrf_failed` |
| 404 | `not_found` |
| 409 | `conflict`；`in_use`（被引用，`references: [{type, id, name}]`） |
| 429 | `rate_limited` |
| 500 | `internal` |

认证：

- 浏览器：HttpOnly 会话 Cookie `mahiru_admin` / `mahiru_user`。登录与 `me` 返回 `csrf_token`，写请求带 `X-CSRF-Token`。
- API Token：`Authorization: Bearer mht_…`，按 scope 授权，不需要 CSRF。
- 管理端权限：`<资源>:read` / `<资源>:write`。

## 通用 CRUD

相对 `/api/v1/admin`：

| 端点 | 说明 |
| --- | --- |
| `GET /{res}` | 分页：`page` `page_size`（≤ 200）`q` `sort` `order` `<可过滤字段>=<值>`（逗号多选，`null` 为空） |
| `POST /{res}` | 创建 |
| `GET` `PATCH` `DELETE /{res}/{id}` | 读 / 改 / 删 |
| `GET /{res}/{id}/references` | 引用方（阻止删除的）。删除节点会自动把它从套餐、节点分组、用户 / 套餐的单节点限制、经它出去的路由与用户出口里移除，它的入站（没有别的节点或落地出站在用时）一起删除；删除服务器会一起删除它的节点、入站、独立转发规则、在它上面运行的出站和它的路由，并让在线的 Agent 卸载自己。只有别的服务器建在它上面的东西（中转节点、转发链 / 规则、落地出站、节点出站）会阻止删除 |
| `POST /{res}/batch` | `{action, ids(≤ 500), payload}` → `[{id, ok, error?}]` |
| `GET /meta/resources` | 字段、枚举、引用、过滤、权限、批量动作；`not_enforced: true` = 保存但数据面不执行 |

资源：`servers` `server-groups` `server-addresses` `core-instances` `inbounds` `outbounds` `nodes` `node-groups` `forward-rules` `forward-chains` `routing-policies` `routing-rules` `user-exits` `lb-policies` `private-links` `wireguard-interfaces` `wireguard-peers` `dns-policies` `users` `plans` `subscriptions` `subscription-templates` `rule-sets` `dns-providers` `domains` `dns-records` `certificates` `nginx-services` `external-subscriptions` `external-nodes` `speedtest-tasks` `notification-channels` `alert-rules` `alert-events` `announcements` `admins` `roles` `api-tokens` `backups`

- 无通用创建：`users` `api-tokens` `certificates` `backups` `external-nodes` `alert-events`。
- 只读：`tasks` `speedtest-results`。
- 字段与 `internal/model` 的 JSON tag 一致。

## 公开

| 端点 | 请求 → 响应 |
| --- | --- |
| `GET /healthz` · `/readyz` | 存活 / 数据库可用（否则 503） |
| `GET /api/v1/system/info` | `{name, icon_version, version, initialized, default_locale, telegram_mini_app}` |
| `POST /api/v1/setup/check` | 仅未初始化：`{token}` → `{database, public_url}`；设置链接无效时 403 |
| `POST /api/v1/setup/database` | 仅未初始化：`{token, driver: sqlite\|postgres, host, port, user, password, name, sslmode}` → `{restart}`；PostgreSQL 先测连接，写 `database.json` 后面板重启 |
| `POST /api/v1/setup/restore` | 仅未初始化、SQLite：multipart `token, passphrase?, file` → `{restart, created_at}`；校验备份后面板重启进入恢复的数据库（连同主密钥） |
| `POST /api/v1/setup/remote/list` · `…/remote/restore` | 仅未初始化、SQLite：`{token, source: {target: s3\|r2\|webdav\|gdrive, config}}` → 备份列表；restore 再带 `name, passphrase?` → `{restart, created_at}` |
| `POST /api/v1/setup` | 仅未初始化：`{token, site_name, public_url, agent_url, admin_username, admin_password, admin_email, locale}` → 201 `{admin_id}`；成功后设置链接作废 |
| `POST /api/v1/auth/login` | `{username, password, totp_code?, recovery_code?, captcha_token?}` → `{kind:"admin", admin}` / `{kind:"user", user, csrf_token}` |
| `POST /api/v1/admin/auth/login` · `/api/v1/user/auth/login` | 同上，只登录管理员 / 用户 |
| `GET` `POST /api/v1/user/auth/invites/{token}` | 邀请：`{expires_at, site_name}`（无效 404）；POST `{username, email?, password}` → 201 `{id, username}` |
| `GET /api/v1/captcha/config` | `{enabled, provider, site_key?}` |
| `GET /branding/icon` | 面板图标（ETag，缓存 5 分钟） |
| `GET /rules/{name}` | 规则集文本；`geosite-<代码>.<list/yaml/qx/json>`、`geoip-<代码>.<…>` 为面板 geo 数据库的列表（供读不了 geo 代码的客户端，见 PROTOCOLS） |
| `GET /install-agent.sh` | Agent 安装脚本 |
| `GET /.well-known/acme-challenge/{token}` | ACME HTTP-01 |
| `POST /mcp` | MCP（JSON-RPC），需管理员登录或 Token |

## 管理端

以下相对 `/api/v1/admin`。

### 账号

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /auth/logout` | 204 |
| `GET /auth/me` | 管理员 + `role` `permissions` `csrf_token` |
| `POST /auth/password` | `{current_password, new_password}` → 204 |
| `POST /auth/totp/setup` · `/enable` · `/disable` | `{secret, otpauth_url}` · `{code}` → `{recovery_codes}` · `{password, code}` → 204 |
| `GET /auth/sessions` · `DELETE /auth/sessions/{id}` | 会话（`current` 标本会话） |
| `GET /permissions` | `{permissions, resources, special}` |
| `POST /admins/{id}/reset-password` | `{password}` → 204 |
| `POST /api-tokens` | `{name, scopes, expires_at?, allowed_cidrs?, rate_per_min?, mcp?}` → 201 `{token, api_token}` |
| `POST /api-tokens/{id}/rotate` · `/revoke` | 201 `{token, api_token}` · 204 |
| `GET /login-logs` · `/audit-logs` | 分页日志（过滤：`q`、类别、结果、时间等） |

### 服务器

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /servers/{id}/registration-token` | `{token, expires_at, install_command}` |
| `POST /servers/{id}/rotate-credential` · `/revoke-credential` | 204 |
| `POST /servers/{id}/resync` | `{revision, changed}` |
| `GET /servers/{id}/metrics?range=1h/6h/24h/7d/30d` | `[ServerMetric]` |
| `GET /servers/{id}/state` | `{desired_revision, desired_digest, applied_revision, applied_digest, in_sync, last_apply_error, online, connected_via, last_heartbeat_at}` |
| `GET /servers/{id}/revisions` · `POST …/revisions/{rev}/rollback` | 配置版本 / 回滚 |
| `GET /servers/{id}/interfaces` · `/bundle-preview` · `/logs` | `[ServerInterface]` · `{bundle, warnings}`（打码）· `{lines}` |
| `GET` / `PUT /servers/{id}/xray` | Xray 管理：`{log_level, metrics, grpc, dns_mode, overrides}`（PUT 只改传入的字段，服务器还没有 Xray 实例时创建），GET 另含 `manage`、`core`（最近上报的运行状态）、`dns`（DNS 检测结果）、`dns_policy` |
| `POST /servers/{id}/tasks` | `{kind, params, timeout_sec?, max_attempts?, depends_on?}` → 201 `AgentTask`（kind 见 AGENT.md） |
| `POST /servers/{id}/nginx/install` | 201 `AgentTask` |
| `GET` `POST` `DELETE /servers/{id}/warp` | `{installed, outbound_id?, account_type?, plus}`；POST 安装（201）；DELETE 204 |
| `PUT /servers/{id}/warp/license` | `{license}` → 同上 |
| `POST /tasks/{id}/cancel` · `GET /tasks/{id}/events` | 204 · SSE |

`servers` 每行带 `node_count` `agent_latest`；批量动作 `maintenance_on` `maintenance_off` `resync`；改 `traffic_monitor` 需 `traffic:monitor`。

### 入站 / 出站

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /inbounds` | 通用创建，同时生成同名节点；`core_instance_id` 可省略 |
| `POST /inbounds/preview` · `GET /inbounds/{id}/preview` | 未保存 / 已保存入站 → `{core, config, listen}` |
| `POST /inbounds/{id}/clone` | 201 `Inbound` |
| `POST /inbounds/allocate-port` | `{server_id, network?, count?}` → `{port}` |
| `POST /inbounds/auto-certificate` | `{server_id}` → `{certificate_id, name, self_signed, created}` |
| `POST /inbounds/reality-targets` | `{server_id, domains?}` → `[{domain, source, ok, tls13, h2, latency_ms, ips, self}]` |
| `POST /inbounds/generate-reality-keys` | `{private_key, public_key, short_id}` |
| `GET /capabilities/protocols` · `/clients` | 协议注册表 · 客户端能力 |
| `POST /outbounds/{id}/test` | `{server_id?, probe_url?}` → 201 `AgentTask`（结果 `{ok, latency_ms, egress_ip, error}`） |
| `POST /outbounds/landing` | `{landing_server_id, entry_server_id?, inbound_id?, protocol?, address?, name?}` → 201 `Outbound` |
| `POST /outbounds/{id}/rotate-link` · `/outbounds/import` | 204 · `{text, server_id?}` → `[Outbound]` |

### 节点

| 端点 | 请求 → 响应 |
| --- | --- |
| `GET /nodes?protocol=` | 每行另带 `protocol` `transport` `security` `connect` `plans` `exit_name?` |
| `GET /node-protocols` | `[{protocol, count}]`（SS2022 = `shadowsocks2022`） |
| `GET /nodes/{id}/share?user_id=` | `{uri, qr_text, granted}`（需 `users:credentials`）。SOCKS5 的 `uri` 和 `qr_text` 均为 `socks5://` 代理地址，用户名和密码分别进行百分号编码，不带名称片段。 |
| `POST /nodes/{id}/sub-nodes` | `{name, type?, outbound_id?, routing_policy_id?, ratio_num?, ratio_den?, tags?, speed_limit_bps?}` → 201 `Node` |
| `GET /nodes/{id}/landing-options` | 返回 `{id, name, country_code, external, protocol?, subscription?}[]`。需要 `nodes:write` 和 `outbounds:write`，有 `external:read` 时还包含管理员已启用且未下线的外部节点。 |
| `POST /nodes/{id}/exits` | `{scope:"node"/"sub", landing_node_ids?, outbound_id?, routing_policy_id?, clear?, …}` → `{node}` / 201 `{nodes}`。按顺序提交落地候选 ID，支持受管节点和外部节点（`exn_…`）。整个节点单选，子节点最多 20 个，权限同候选列表。 |
| `GET /nodes/{id}/relations` | `{node, server?, inbound?, outbound?, children, plans, groups, users_count}` |
| `GET /nodes/{id}/related` | 同入站节点 `[{id, name, parent_node_id, country_code}]` |
| `POST /nodes/relay` | 见下 |
| `GET /node-groups/{id}/members` | `[Node]` |

`POST /nodes/relay`（需 `chains:write` + `nodes:write`）：`{target_node_id}` 或 `{target_address, target_port, protocol: tcp/udp/both}`，加 `server_ids`（1–5，第一台为入口）、`listen_port?` `name?` `related_node_ids?` `via_tunnel?` → 201 `{chain_id, deployment, node, entry, tunnel?}`。手填地址只转发，`node` 为 `null`；部署还没完成时 `node` 也是 `null`，节点在部署完成后创建（界面轮询链的状态）。

### 转发链

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /forward-chains/{id}/validate` | `{ok, issues:[{level, code, message, node_id?, edge_id?}]}` |
| `POST /forward-chains/{id}/deploy` | `Deployment` |
| `GET /forward-chains/{id}/preview` | `{rules, entries, exit?, exit_node_id?}`（不部署） |
| `GET /forward-chains/{id}/status` | `{status, version, deployed_version, deployment?, hops, edges}` |
| `GET /forward-chains/{id}/versions` · `POST …/versions/{v}/restore` | 版本 / 恢复 → `ForwardChain` |

`edges[]`：`{edge_id, active, latency_ms, loss_pct, availability, healthy_targets, reported_targets}`；`loss_pct` 未测量，恒为 `null`。

### 路由 / 网络

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /routing-policies/{id}/reorder` | `{rule_ids}` → 204 |
| `GET /routing-policies/{id}/analysis` | `{issues:[{rule_id?, kind, message, other_rule_id?}]}`，kind：`invalid` `shadowed` `conflict` `loop` |
| `POST /routing/simulate` | `{server_id? inbound_id? node_id? user_id? domain? ip? port? network? …}` → `{action, action_name, matched, trace, issues}` |
| `GET /routing/preview?server_id=&core_instance_id=` | `{rules, final, synthetic_outbounds, issues}` |
| `POST /private-links/{id}/provision-wireguard` | `{subnet, port_a?}` → `{interface, address_a, address_b, listen_port}` |

### 用户 / 套餐

| 端点 | 请求 → 响应 |
| --- | --- |
| `GET /users?state=online/over/near/expiring/expired` | 另带 `plans` `traffic_used` `traffic_limit` `plan_expires_at` `month_up` `month_down` |
| `POST /users` | `{username, password, email?, group_id?, plan_id?, remark?, parent_id?}` → 201 `User` |
| `POST /users/import` · `GET /users/export` | `[同上]`（≤ 5000）→ `[{username, id?, error?}]` · CSV |
| `GET /user-stats` | 用户页汇总（在线、超额、将到期、配额分布、日活）；`online_users[id].nodes` 为 `{id, name, conns, server?}`，`server: true` 表示旧 Agent 只报了服务器合计（名字是服务器名）；`pending`：概览实时期间各用户还没记账的字节 |
| `GET` `POST /users/{id}/entitlements` | `[权益 + plan_name, remaining, usable]`；POST `{plan_id, starts_at?, priority?, remark?}` → 201 |
| `GET /users/{id}/nodes` | `[{node, identity, share_uri}]`（需 `users:credentials`） |
| `POST /users/{id}/reset-password` · `/reset-subscription` · `/rotate-credentials` | `{password}` → 204 · 204 · `{rotated}` |
| `GET /entitlements/expiring?days=7` | `[{entitlement_id, user_id, username, plan_name, status, expires_at}]` |
| `PATCH /entitlements/{eid}` | `{priority?, overrides?, remark?, reset?}` → 权益 |
| `POST /entitlements/{eid}/{action}` | `renew {days}` `add-traffic {bytes}` `reset-traffic` `cancel` `suspend` `resume` → 权益 |
| `POST /plans/{id}/sync` | `{mode:"existing"}` → `{updated}` |
| `GET` `POST /user-invites` · `DELETE /user-invites/{id}` | `{id, status, path, url, expires_at, …}`；POST `{expires_hours?(1–720), remark?}` → 201 |

套餐节点改动立即同步到现有权益；流量、限速、有效期只在 `sync` 时同步。`node_limits`：`{节点 ID: {speed_bps?, conn_limit?}}`（见 TRAFFIC.md）。

### 订阅 / 模板

| 端点 | 请求 → 响应 |
| --- | --- |
| `GET /my-subscriptions` | 当前管理员的订阅（形同用户端 `GET /subscriptions`，另有 `enabled`） |
| `GET /subscriptions/{id}/preview?format=` | `{content_type, body, filtered, warnings, headers}` |
| `GET` `POST /subscriptions/{id}/tokens` | 最近 20 个令牌；POST 轮换 → 201 `{token, url, short_url, urls}` |
| `POST /subscription-templates/{id}/render` | `{format, user_id?}` → `{body, filtered, warnings}` |
| `POST /subscription-templates/preview` | `{format, client?, content, user_id?}` → `{body, filtered, warnings, client, nodes}` |
| `POST /subscription-templates/fetch` | `{url}` → `{content, format, url, name}`（≤ 512 KB） |
| `GET /subscription-templates/formats` | `[{format, name, ext, clients}]` |

模板 `kind`：`rules`（代理组 / 规则 / DNS）或 `file`（完整配置，`format`：`clash` `singbox` `surge` `loon` `quanx`）。选用顺序：订阅按格式 `template_ids` → 订阅 `template_id` → 管理员给该用户的 → 套餐 `template_id` → 客户端模板 → 格式默认 → 默认规则模板。

### 证书 / DNS / 规则集 / Nginx / 外部节点

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /certificates/import` | `{name, cert_pem, key_pem, id?}` → 201 |
| `POST /certificates/self-signed` | `{name, domains, days?}` → 201 |
| `POST /certificates/acme` | `{name, domains, challenge_type, dns_provider_id?, acme_email, ca_url?, agree_tos}` → 201 |
| `POST /certificates/{id}/issue` · `/renew` · `/deploy` · `/revoke` | `{status:"issuing"}` · 同 · `{scheduled:true}` · 204 |
| `GET /certificates/{id}/key` | `{key_pem, cert_pem}`（需 `certificates:read_key`） |
| `GET /dns-providers/kinds` | `{类型: 凭据字段}` |
| `POST /dns-providers/{id}/test` · `GET …/zones` | `{ok, error?}` · 区域列表 |
| `POST /domains/{id}/sync` | `{created, updated}` |
| `POST /rule-sets/{id}/update` · `GET …/preview` | `RuleSet` · `{lines, entries, truncated}` |
| `GET /rule-sets/{id}/versions` · `POST …/versions/{v}/restore` | 版本 / 恢复 |
| `POST /nginx-services/{id}/apply` · `GET …/preview` | `{scheduled:true}` · 渲染结果 |
| `POST /external-subscriptions/{id}/sync` | `{created, updated, missing}` |
| `POST /external-nodes/import` | `{text, subscription_id?}` → `{created, updated, errors}` |
| `POST /external-nodes/{id}/as-outbound` · `/as-node` | 201 `Outbound` · 201 `Node` |

### 测速

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /speedtests/run` | `{kind, targets:[{kind,id}], server_ids, params?, name?}` → 201 `SpeedtestTask` |
| `POST /speedtest-tasks/{id}/run` | `SpeedtestTask` |
| `GET /speedtests/sources` | `{panel:{available, reason}}` |

`kind=proxy`：`params.mode` = `latency` / `speed`（`params.threads` 1–8）。`server_ids` 可含 `panel`（面板本机执行，结果 `server_id` 为空）。

### 统计 / 监控 / 通知

| 端点 | 请求 → 响应 |
| --- | --- |
| `GET /dashboard/summary?range=24h/7d/30d`（`traffic.rate_up/rate_down`：在线用户的上传 / 下载速度之和，字节/秒） | `users` `servers` `nodes` `chains` `traffic` `top` `top_totals` `daily` `server_quota` `online` `resources` `expiring` `recent_tasks` `recent_events` |
| `GET /dashboard/topology` | `{nodes:[{id, kind:server/external, …}], edges:[{id, from, to, kind:chain/landing/private_link, ref_id, healthy?}]}` |
| `GET /traffic/series?dim=&id=&bucket=hour/day&from=&to=` | `[{ts, up, down, billed}]` |
| `GET /traffic/top?dim=&from=&to=&limit=10` | `[{id, name, up, down, billed}]` |
| `GET /traffic/daily?from=&to=` | 流量统计 · 每日用量（≤ 31 天）：`{from, to, users:[{user_id, username, admin, up, down, nodes:[{id, name, up, down}], ips:[{id, up, down}]}]}`，原始字节；节点来自账本，IP 来自各服务器上报的按 IP 流量 |
| `GET /traffic/ledger` · `/traffic/export` | 分页账本（按 `user_id` 等过滤）· CSV |
| `GET /traffic/report/servers?from=&to=&tz=` | 流量统计 · 按服务器：日期为浏览器的本地日（`tz` = 与 UTC 相差的分钟数，`from`/`to` 为 `YYYY-MM-DD` 且都包含）。`{total, days:[{day, iface, node, link, forward, probe, other}], servers:[{id, name, deleted, quota_bytes, quota_used, parts, days, nodes, users}]}`：网卡总量（不含 `lo`、`mh*`、`docker*`、`veth*`）、节点流量、中转 / 系统（落地链路）、转发、测速，其余为其他流量 |
| `GET /traffic/report/user?user_id=&period=current\|previous&from=&to=&tz=` | 流量统计 · 按用户 / 连接IP：套餐当前或上一周期（不传 `period` 时用 `from`/`to`），`{up, down, billed, plan, avg7, days, servers:[{…, nodes}], nodes, ips:[{ip, first, last, hours, up, down}]}`，来自账本与按 IP 流量 |
| `GET /traffic/report/node?node_id=&from=&to=&tz=` | 流量统计 · 按节点：`{up, down, billed, days, users}` |
| `GET /traffic-monitor?group=host/user/node/hour/detail&from&to&server_id&node_id&user_id&q&limit` | `{rows, total, from, to, monitored_servers, retain_days}`；`total` 含不同网站数 `hosts`、用户数 `users`；`retain_days` 为记录保留天数（站点设置“流量监听保留”），所选范围更长时页面提示只有这么多天（需 `traffic:monitor`）。实时连接走 SSE 主题 `traffic.live`；实时页可按服务器、用户筛选（可同时选），同一用户在同一服务器连同一目标的连接合并为一行，不同来源 IP、节点 → 出站、TCP/UDP 列在行内 |
| `GET /events/stream` | SSE `{topic, at, data}` |
| `GET /logs?level=&q=&limit=` | 面板日志行 |
| `GET /notifications` · `POST /notifications/read` | `{items, unread}` · `{ids?}` → 204 |
| `POST /notification-channels/{id}/test` | `{ok, error?}` |
| `GET /alert-events/catalog` | 告警事件名 |

`dim`：`user` `node` `server` `inbound` `outbound` `forward_rule` `chain` `iface` `link` `plan` `entitlement` `total`。SSE 主题前缀：`server.` `task.` `deploy` `alert` `traffic.` `access.changed` `resource.`。

### 设置 / 更新 / 备份

| 端点 | 请求 → 响应 |
| --- | --- |
| `GET` `PUT /settings` | `settings.Site`（PUT 不改 `agent_url`） |
| `POST` `DELETE /settings/branding/icon` | multipart `file`（PNG/JPEG/GIF/WebP，≤ 1 MB）/ 恢复默认 → `{icon_version}` |
| `GET` `PUT /settings/captcha` | `{site_key, secret_set, enabled, disabled_by_env}`；PUT `{site_key, secret_key?, clear?}` |
| `GET` `PUT /settings/telegram` | Bot 设置 `{enabled, bot_token, bot_name, notify: {alerts, server_status, login, subscription, daily, daily_at}}`；`bot_name` 由面板从 Telegram 读取；PUT → 204 |
| `POST /users/{id}/telegram/bind-code`、`DELETE /users/{id}/telegram` | 管理员替用户生成绑定码 / 解绑（`users:write`） |
| `GET` `PUT /settings/backup` · `POST …/test` | 备份设置（`targets`：`s3` `r2` `webdav` `gdrive` `telegram` 任选多个）；PUT → 204；test → `{ok, step?, error?, results: [{target, ok, step?, error?}]}` |
| `POST /settings/hide-panel/check` | `{items:[{key, ok, warning?, detail?}]}` |
| `POST /agent-address/check` · `/test` | `{url}` → `{url, host, ips, reaches_panel, panel_port}` · `{url, server_id}` → `{ok, result}` |
| `POST /agent-address/apply` · `GET …/status` | `{url}` → 202 切换任务 · 最近一次切换或 `null` |
| `GET /updates` | `{panel, servers, agent_binaries, agent_bundle}` |
| `POST /updates/agents` | `{server_ids, kind?, version?, parallel?, pin?}` → 201 `[AgentTask]` |
| `GET` `POST /updates/panel` | `{current, updater, latest?, available?, check_error?}`（`?refresh=1`）；POST `{target:panel/agent, version?, reinstall?}` → 202 |
| `POST /backups` · `GET /backups/{id}/download` · `DELETE /backups/{id}` | 201 `BackupRecord` · 文件 · 204（删除记录与本地备份文件，`?remote=1` 一并删除 S3 / R2 / WebDAV / Google Drive 上的备份） |
| `POST /backups/{id}/restore` | `{dry_run, passphrase?}` → 预览（需 `backups:restore`） |
| `POST /backups/upload` | multipart `file`（≤ 1 GiB）→ 201 `BackupRecord` |
| `GET /backups/remote` · `POST /backups/remote/import` | 已配置的云端存储里的备份 `[{target, files: [{name, size, modified}], error?}]`；导入 `{target, name}` → 201 `BackupRecord` |

## 用户端 `/api/v1/user`

| 端点 | 请求 → 响应 |
| --- | --- |
| `POST /auth/logout` | 204 |
| `GET /me` | `{user: {id, created_at, username, email, status, telegram_id, last_login_at, last_active_at, banned_reason}, csrf_token, traffic_monitor}` |
| `POST /password` | `{current_password, new_password}` → 204 |
| `GET /entitlements` | `[{id, plan_id, plan_name, status, usable, priority, traffic_limit, unlimited, used_up, used_down, remaining, starts_at, expires_at, reset, next_reset_at}]` |
| `GET /nodes` | `[{id, name, region, country_code, protocol, health, latency_ms, tags, maintenance, type}]` |
| `GET` `POST /subscriptions` | `[{id, name, url, urls, short_url, clients, template_ids, max, created_at}]`；POST `{name, template_ids?}` → 201 `{id, name}`（≤ 10 个） |
| `PATCH` `DELETE /subscriptions/{id}` | `{name}` → 204 · 204（最后一个不能删） |
| `POST /subscriptions/{id}/reset` | 204 |
| `PUT /subscriptions/{id}/templates` | `{template_ids:{clash?, singbox?, surge?, loon?, quanx?}}` → `{template_ids}` |
| `GET` `PUT` `DELETE /subscriptions/{id}/config` | 编辑配置：订阅自己的 Mihomo / Clash 配置 `{content, own}`；PUT `{content}`（先用订阅的节点试渲染）；DELETE 恢复使用模板。管理端同路径（`/api/v1/admin/subscriptions/{id}/config`，任意订阅） |
| `GET` `PUT /subscriptions/{id}/groups` | 编辑节点：`{groups:[{name, type, proxies, include_all, filter?}], nodes}`；PUT `{groups}` 写回配置（其余内容不变，缺少的组删除） |
| `GET /templates` | `{templates:[{id, name, format, remark, mine, is_default, updated_at}], formats, max_own}` |
| `GET` `PUT` `DELETE /templates/{id}` · `POST /templates` | 含 `content`；写入 `{name, format, content}`（≤ 10 个，≤ 512 KB） |
| `POST /templates/preview` | `{format, client?, content}` 或 `{id}` → `{body, filtered, warnings, client, nodes}`（每分钟 30 次） |
| `GET /traffic/series?bucket=&from=&to=` | `[{ts, up, down, billed}]` |
| `GET /traffic/ips` | 日志：本周期（最近一次重置或套餐开始起，无套餐为 30 天）各 IP 用量 `{from, ips:[{ip, up, down, nodes, last_at}]}` |
| `GET /announcements` · `POST /announcements/read` | 公告，每条带 `read`、`popup`；read `{ids?}`（不传为全部）标记已读 |
| `POST /telegram/bind-code` | `{code, command, bot_name, link, expires_at}`；`command` 是 `/start CODE`，`link` 是打开机器人并发送它的 t.me 链接 |
| `GET /permissions` | 套餐授予的自助能力与已用配额 |
| `GET /forward-servers` | `[{id, name, region, country_code}]` |
| `GET` `POST /forward-rules` · `DELETE /forward-rules/{id}` | 列表另带 `server_name` `connect_host`；POST `{name, server_id, node_id, protocol}` → 201 |
| `GET` `POST /exit-bindings` · `DELETE /exit-bindings/{id}` | POST `{name, external_node_id, scope, match}` → 201 `{ok}` |
| `GET` `POST /external-nodes` · `DELETE /external-nodes/{id}` | POST `{text}` → 201 `{created}` |

转发、出口绑定、外部节点需要套餐授权。

## 订阅

`GET /sub/{token}?format=…`，短链 `GET /s/{code}`。

- `format`：`mihomo` `clash-verge` `clash` `stash` `singbox` `surge` `loon` `quanx` `shadowrocket` `v2rayn` `v2rayng` `uri` `base64`；不填按 User-Agent 识别。
- 响应头：`Subscription-Userinfo` `Profile-Update-Interval` `Content-Disposition`。
  - 管理员的订阅：全部启用的节点（含隐藏节点、外部节点、外部订阅与导入链接中的外部节点，不含维护中和用户自己的）。
  - `Content-Disposition` 的文件名即客户端里的配置名：`用户名-订阅名称`（套餐订阅用站点名称）；导入深链的 `name` 相同。
  - `Subscription-Userinfo`：`upload` / `download` 为所选权益的已用量（管理员账户无套餐，为本月实际用量）；`total` 为限额合计，含不限流量权益时为 1 PiB；`expire` 为最晚到期时间，永久时为 2100-01-01。这个头没有“不限”的写法，客户端（如 FlClash）只在 `total > 0` 时显示用量、`expire > 0` 时显示到期，所以沿用其他面板的约定。
- 404 不存在或停用；410 已吊销 / 过期；429 超频（每令牌、每 IP，默认每分钟 30 次）；400 未知格式；503 渲染失败。

## Agent `/api/agent/v1`

| 端点 | 说明 |
| --- | --- |
| `POST /register` | 一次性令牌注册（仅 HTTPS） |
| `GET /ws` · `POST /poll` | WebSocket 主通道 · HTTP 轮询备用 |
| `GET /ping` | 校验凭据 → `{server_id}` |
| `GET /whoami` | `{panel}` |
| `GET /download/{file}` | Agent 程序（加 `.sha256` 取校验和） |
| `GET /geodata/{file}` | geo 数据 |

消息与任务白名单见 [AGENT.md](AGENT.md)。
