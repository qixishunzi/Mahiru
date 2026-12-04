<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 数据库

- 表结构只看 `internal/model`（GORM）；`model.All()` 列出全部表。
- 这里只列关键字段，全集以代码为准。
- SQLite（默认）或 PostgreSQL。

## 约定

| 项 | 规则 |
| --- | --- |
| 主键 | `pkg/id`：`<前缀>_<26 位 ULID>`，如 `srv_01JD…`；备份恢复后不变 |
| 时间 | `created_at` / `updated_at`，UTC |
| 删除 | 不软删；先查引用（各模块 `References`，`internal/crud` 删除前调用，被引用返回 409 `in_use`），再删，再审计 |
| 流量 | `int64` 字节 |
| 倍率 | 两个整数 `*_num` / `*_den` |
| JSON 列 | `model.JSON[T]`；SQLite 用 TEXT，PostgreSQL 用 JSONB |
| 加密列 | `secret.String` / `secret.JSON`：AES-256-GCM，格式 `v<版本>:<base64url(nonce‖密文)>` |

- `secret.String` 在 API 里显示 `******`；`secret.JSON` 输出明文，调用方自己脱敏。

## 迁移

- 记录表 `database_migrations(version, name, applied_at)`。
- 模型结构变了就自动同步表；SQLite 先备份（`pre-migrate`）。
- 数据迁移（`internal/database/migrate.go`）：

| 版本 | 名称 | 内容 |
| --- | --- | --- |
| 1 | `initial` | 空 |
| 2 | `chinese-names` | 面板生成的英文文本改中文、ID 换名称；用户填的不动 |
| 3 | `chinese-names-2` | 再跑一次，补旧“未安装内核”告警 |
| 4 | `chinese-names-3` | 再跑一次，补英文的配置版本原因 |

## 主要关系

```
roles 1─* administrators;  user_groups 1─* users
users 1─* user_sessions / user_entitlements / user_credentials / subscriptions
plans 1─* user_entitlements;  subscriptions 1─* subscription_tokens
servers 1─* core_instances 1─* inbounds 1─* nodes
servers 1─1 agent_credentials;  servers 1─* config_revisions / agent_tasks
nodes *─1 outbounds / forward_chains / routing_policies
forward_chains 1─* forward_rules;  routing_policies 1─* routing_rules
traffic_batches 1─* traffic_ledger;  traffic_aggregates
```

## 关键表

身份：

| 表 | 关键字段 |
| --- | --- |
| `administrators` | username（唯一）, password_hash, role_id, totp_secret（加密）, recovery_codes（哈希） |
| `users` | username / email（唯一）, group_id, parent_id, status, 限速 / 连接 / 设备, node_limits, ratio_num/den |
| `user_sessions` | subject_kind（admin / user）, token_hash（唯一）, csrf_token, expires_at |
| `user_invites` | token_hash（唯一）, token（加密）, expires_at, used_at；过期 7 天后清理 |
| `api_tokens` | token_hash（唯一）, scopes, expires_at, revoked_at, allowed_cidrs, rate_per_min |

服务器：

| 表 | 关键字段 |
| --- | --- |
| `servers` | comm_address, public_ipv4/6, 端口范围, monthly_quota_bytes, quota_mode, quota_used_bytes, quota_adjust_bytes, quota_cycle_start, expire_at, traffic_monitor, desired / applied_revision |
| `agent_credentials` | server_id（唯一）, token_hash, prev_token_hash（轮换过渡）, revoked_at |
| `registration_tokens` | token_hash（唯一）, expires_at, used_at |
| `core_instances` | kind = `xray`；每台服务器一个，建第一个入站时自动生成 |
| `config_revisions` | revision, digest, bundle, status；`(server_id, revision)` 唯一 |

网络：

| 表 | 关键字段 |
| --- | --- |
| `inbounds` | protocol, listen, port, transport, security, settings, reality_private_key / ss_server_key（加密）, allow_anonymous, source_acl |
| `outbounds` | server_id（空 = 全局）, kind（direct / block / dns / proxy / landing / node / external / wireguard / group / custom）, proxy（加密）, members |
| `nodes` | type, inbound_id, outbound_id, host, port, 上下行倍率, speed_limit_bps, billing_point |
| `user_credentials` | identity（`u.<用户>.<节点>`，唯一）, uuid / secret（加密）；`(user_id, node_id)` 唯一 |
| `link_credentials` | 内部链路凭据，和用户凭据分开 |
| `forward_rules` | protocol（tcp / udp / both）, listen_port, targets, engine, 限速 / 配额 / 连接, chain_id, chain_version |
| `forward_chains` | mode, status, graph, version, deployed_version |

套餐与流量：

| 表 | 关键字段 |
| --- | --- |
| `plans` | type, traffic_bytes, duration_days, 限速 / 设备 / 连接, node_ids, node_group_ids, node_limits, reset, ratio |
| `user_entitlements` | snapshot（套餐快照）, priority, traffic_limit, used_up/down, expires_at, next_reset_at, status, overrides |
| `traffic_batches` | id = Agent batch_id（主键，用于幂等） |
| `traffic_ledger` | kind（usage / adjust / reset / grant）, raw_up/down, billed_up/down；usage 每小时一行（`at` = 该小时开始，面板时区），同一用户、权益、节点、服务器、备注的批次累加进去，`batch_id` 为空；其他类型每次一行 |
| `traffic_aggregates` | bucket（hour / day）, dim, dim_id, ts；四者联合唯一 |
| `subscriptions` | template_ids（按格式选的配置文件模板）, entitlement_ids |
| `subscription_templates` | kind（rules / file）, format, user_visible, owner_user_id |

## 事务

| 操作 | 范围 |
| --- | --- |
| 流量入账 | 批次 + 账本 + 扣减 + 聚合，一个事务；批次主键冲突 = 重复 |
| 分配 / 续期 / 调流量 | 权益 + 账本 + 审计 |
| 删除 | 引用检查 + 删除 + 审计；各服务器生效靠期望状态异步完成 |
| 新配置版本 | `(server_id, revision)` 唯一约束防并发 |

- 扣减用 `used_up = used_up + ?`，不读改写。
- SQLite：WAL、`BEGIN IMMEDIATE`、`busy_timeout` 10 秒、最多 8 连接；PostgreSQL 最多 20 连接。
