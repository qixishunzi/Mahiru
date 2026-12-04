<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# Agent

代码在 [Mahiru-Agent](https://github.com/qixishunzi/Mahiru-Agent)。面板和 Agent 的契约是该仓库的 `agentproto` 包（`proto.go`、`spec.go`），协议版本 `proto = 1`。改协议时两个仓库一起改。

## 文件

| 路径 | 内容 |
| --- | --- |
| `/usr/local/bin/mahiru-agent` | 程序（内嵌 Xray） |
| `/usr/local/bin/mahiru-node` | 管理脚本（`scripts/mahiru-node.sh`） |
| `/etc/mahiru/agent.json` | 配置和凭据（0600） |
| `/var/lib/mahiru-agent` | 状态、快照、Spool、geo 数据、`xray-error.log` |

命令：`mahiru-agent run | register | info | proxy-test | version`。

## 注册

1. 面板为服务器生成一次性令牌：`POST /api/v1/admin/servers/{id}/registration-token`（默认 30 分钟，只存哈希）。
2. 服务器上运行 `/install-agent.sh`（面板填好了自己的地址；下载到临时文件后用 `sh` 运行，Alpine 上会先装 bash），参数 `--token`，可选 `--panel`、`--pin sha256//…`、`--poll`。systemd 写 `mahiru-agent.service`，OpenRC 写 `/etc/init.d/mahiru-agent`（supervise-daemon 负责重启，日志 `/var/log/mahiru-agent.log`）；容器里不写需要命名空间的沙箱选项。
3. Agent 调 `POST /api/agent/v1/register`：`{token, agent_version, host}`。
4. 面板返回 `{server_id, credential, ws_url, poll_url}`，凭据只返回这一次。
5. 之后每个请求带 `Authorization: Mahiru-Agent <server_id>:<credential>`。

## 连接

| 方式 | 端点 | 说明 |
| --- | --- | --- |
| WebSocket | `GET /api/agent/v1/ws` | 默认。面板每 30 秒 ping；断线重连退避 1s → 60s |
| HTTP 轮询 | `POST /api/agent/v1/poll` | 请求体是 Agent 的消息数组，响应是待发消息。`--poll` 固定使用；WebSocket 连续失败 3 次时临时改用 5 分钟 |

其他端点：

| 端点 | 用途 |
| --- | --- |
| `GET /api/agent/v1/geodata/{geoip.dat,geosite.dat}` | 下载 geo 数据（支持 `If-None-Match`） |
| `GET /install-agent.sh` | 安装脚本 |
| `GET /api/agent/v1/download/mahiru-agent-linux-{amd64,arm64}[.sha256]` | 下载 Agent 程序或其 SHA-256 |
| `GET /api/agent/v1/ping` | 用凭据检查新地址是否可用 |
| `GET /api/agent/v1/whoami` | 面板确认地址指向自己 |

## 消息

信封：

```json
{"type":"heartbeat","id":"msg_…","ts":"2026-12-01T12:00:00Z","reply_to":"","payload":{}}
```

Agent → 面板：

| type | 内容 |
| --- | --- |
| `hello` | 版本、`proto`、`boot_id`、已应用的 revision 和摘要、能力、主机信息、待发批次数、运行中的 Agent 程序的 SHA-256（`binary_sha256`，面板据此判断升级是否真的生效） |
| `heartbeat` | 指标、内核状态、转发状态、网卡、每个用户的在线设备数、在线用户的源 IP / 连接数 / 各节点连接数 / 速度（`online`）、是否离线模式；`live_watch` 期间还有 `pending` |
| `state_report` | `{revision, digest, status, stage, error}`，status 为 `applied` / `failed` / `rolled_back` |
| `traffic_batch` | `{batch_id, seq, period_start, period_end, items, monitor}` |
| `health_report` | 健康检查结果 |
| `task_progress` / `task_result` | 任务进度 / 结果（`succeeded` / `failed` / `cancelled`） |
| `log_batch` | 日志行（已脱敏） |
| `live_conns` | 流量监听开启时的实时连接 |
| `user_usage` | 每 3 秒：有限制的在线用户在本机的设备 IP、连接数、区间字节和限额（用于跨服务器合计） |

服务器公网地址（`public_ipv4` / `public_ipv6`，节点没填连接地址也没设通信地址时用它）：收到 `hello` 时，取网卡上第一个公网地址；网卡上没有（NAT 机器、网卡只有内网地址）时，用 Agent 连到面板的来源 IP（经 CDN 时按站点设置的真实 IP 取法）。内网、回环、100.64.0.0/10 不算。已有值不会被覆盖。

面板 → Agent：

| type | 内容 |
| --- | --- |
| `desired_state` | 完整 Bundle |
| `access_update` | 只更新访问状态（身份、额度、限制），不产生 revision |
| `task` / `task_cancel` | `{task_id, kind, params, timeout_sec, idempotency_key}` / `{task_id}` |
| `ack` | `{ref, duplicate, error}`，确认流量批次等 |
| `credential_rotate` | `{new_credential}` |
| `cluster_limits` | `{ttl_sec, users}`：用户在其它服务器上的设备 IP、连接数，以及本机分到的限速份额；超过 `ttl_sec` 未刷新则退回单机限额 |
| `live_watch` | `{seconds}`（≤ 60）：有人打开概览时面板每 5 秒发一次（每次 15 秒）。期间心跳每 3 秒一次，带 `pending`（各用户身份已计数但还没进流量批次的字节，读 Xray 计数器但不清零），采集出的批次立刻发出；超时后回到平常节奏。旧 Agent 忽略此消息 |

`agentproto` 里还定义了 `resync`，目前没有使用。

## Bundle

```jsonc
{
  "server_id": "srv_…", "revision": 42, "digest": "sha256:…", "generated_at": "…",
  "cores": [{"instance_id": "…", "kind": "xray", "config": {}, "listen": [{"network": "tcp", "port": 443}]}],
  "forward": [{"id": "…", "protocol": "tcp", "listen": "0.0.0.0:20001", "targets": [], "strategy": "…", "engine": "…"}],
  "access": {
    "version": 7,
    "policy": {"offline_grace_sec": 259200, "enforce": true},
    "identities": [{"identity": "u.<user>.<node>", "user_id": "…", "node_id": "…", "expire_at": "…", "budget_bytes": 1073741824}],
    "limits": {"users": {"<user>": {"up_bps": 0, "down_bps": 0, "max_conns": 0, "max_ips": 0}}, "nodes": {},
               "auto": {"<user>": [{"trigger": "sustained", "threshold_bps": 1000000000, "limit_bps": 200000000, "duration_sec": 30, "limit_sec": 300}]}}
  },
  "certificates": [{"id": "…", "version": 3, "cert_pem": "…", "key_pem": "…"}],
  "wireguard": [],
  "nginx": {"files": [{"name": "…", "kind": "http", "content": "…"}]},
  "port_hops": [],
  "settings": {"heartbeat_sec": 10, "collect_sec": 10, "report_sec": 30, "traffic_monitor": false}
}
```

摘要由 `Bundle.ComputeDigest()` 计算，不含 revision、时间、`access.version`、`access.limits` 和额度，所以改额度和限制不会产生新 revision。

## 应用流程

1. 校验摘要。摘要和当前一样：只更新 revision，直接回报 `applied`。
2. 暂存到 `state/staging/<rev>/`，用内嵌 Xray 构建配置但不启动（等同 `xray run -test`）。每台服务器只允许一个 Xray 实例。配置用到 `geoip:` / `geosite:` 时先从面板取 geo 数据（每 6 小时最多核对一次）。
3. 检查新端口没被占用。
4. 快照当前配置到 `state/snapshots/`，保留 5 份。
5. 应用，然后验证内核端口在监听。
6. 失败就恢复上一份配置，回报 `rolled_back`；连恢复也失败则回报 `failed`。

失败时 `stage` 为 `verify_digest`、`validate`、`port_check` 或 `apply`。

## 内嵌 Xray

Agent 以库的形式内嵌 Xray 分支（`github.com/qixishunzi/Xray-core`，分支 `mahiru`），升级 Agent 就是升级 Xray。

- 只有 VLESS、VMess、Trojan、Shadowsocks、Hysteria 的用户变化时，原地增删用户，其他连接不受影响。其他变化重启内嵌实例。
- 流量直接读内嵌 Xray 的计数器，不靠 gRPC API。面板打开“指标统计” / “gRPC”时配置里才有 `metrics`（`127.0.0.1:11111`）/ `api`（`127.0.0.1:10085`），只监听本机。
- 面板“停止”后 Xray 保持停止：新配置照常接收但不运行，Agent 重启也不启动（`<data_dir>/state/core-stopped`），直到“启动”或“重启”。
- DNS 自动（`CoreConfig.dns_auto`，配置里没有 `dns` 段时）：Agent 启动时、每 10 分钟和 `dns.detect` 任务用系统解析器查几个常见域名。答案在 198.18.0.0/15（主机上有 Fake-IP 透明代理）或查不到时，渲染配置加上直连 DoH（`https+local://` 1.1.1.1 / 8.8.8.8 / 223.5.5.5），没有指定解析方式的 freedom 出站改用 Xray 的 DNS（`sockopt.domainStrategy`）；结果变化时重新应用。检测结果随心跳上报（`dns`）。
- 错误日志写 `<data_dir>/xray-error.log`。

## 限制（limiter）

挂在 Xray 分支的准入 / 整形钩子（`app/dispatcher.SetAdmitter`）上，每个连接经过 `Admit`，每个字节经过整形器。限制随 `access` 下发，立即生效，不重启。

| 限制 | 说明 |
| --- | --- |
| 用户限速 `up_bps` / `down_bps` | 比特/秒，同一用户在本服务器的所有连接共享 |
| 连接数 `max_conns` | 并发连接上限；调低后本机多出的连接（最新的）立即断开 |
| 设备数 `max_ips` | 不同来源 IP 数；断开后保留 60 秒；调低后多出的设备（最后连上的）立即断开 |
| 节点限速 | 该节点所有用户合计 |
| 流量额度 | 逐字节扣减，用完立即断开 |
| 封禁 | 访问守卫封禁的身份：新连接拒绝，现有连接下一次读写时断开 |

`"<user>/<node>"` 可以给某个节点单独设限制。有限速、额度或开了流量监听时关闭 XTLS Vision 的 splice（否则会绕过限制）。

## 访问守卫

每秒检查一次，封禁：

- 已到期的身份；
- 额度用完的身份；
- 离线超过 `offline_grace_sec` 时，全部用户身份。

只在 `policy.enforce` 为真时生效。连回面板、收到新额度后自动解封。

## 离线

- 启动时恢复最后一份配置，面板不在也照常服务。
- 健康检查、故障转移继续运行。
- 流量写入 Spool，重连后按 `seq` 补发，面板按 `batch_id` 去重。

## 任务

只执行白名单里的任务，没有通用 shell。未知 `kind` 一律拒绝。相同 `idempotency_key` 直接返回上次结果（保留最近 1000 个）。

| kind | 参数 | 说明 |
| --- | --- | --- |
| `core.restart` / `core.start` | — | 清除停止状态，重启内嵌 Xray |
| `core.stop` | — | 停止内嵌 Xray，并保持停止直到 `core.start` / `core.restart` |
| `dns.detect` | — | 重新检测本机 DNS（DNS 自动） |
| `core.install` / `core.uninstall` | — | 返回错误：Xray 已内嵌，请升级 Agent |
| `service.reload` | `{name: "nginx"}` | 只允许 nginx |
| `nginx.install` | — | 用系统包管理器安装 |
| `speedtest.run` | `{kind, target, count, max_bytes, max_seconds}` | `kind` 为 `tcp_ping` / `http` / `https` / `download`；下载最多 1 GiB、60 秒 |
| `probe.egress` | — | 出口 IP 和延迟 |
| `outbound.test` | 出站参数 | 通过出站测延迟和下载 |
| `reality.probe` | `{targets}` | 最多 20 个域名，检查能否作 REALITY 目标（TLS 1.3、X25519、h2、证书） |
| `diag.traceroute` / `diag.mtr` | `{target, max_hops}` | 系统有对应工具才可用 |
| `logs.tail` | `{source: agent / xray, lines}` | 最多 2000 行 |
| `agent.upgrade` | `{url, sha256}` | 地址须为 https 或面板地址；边下载边写盘并算 SHA-256（不把程序读进内存），再读 ELF 头确认 CPU 架构（不另起一个进程），然后替换并重启；当前程序已是目标版本时直接完成 |
| `agent.panel_switch` | `{panel_url}` | 换面板地址，见下 |
| `agent.uninstall` | — | 面板删除服务器后发出：同 `mahiru-node uninstall --purge`（服务、程序、配置、数据、Mahiru 的 nftables 表、mh* 网卡、nginx 文件），由独立的 shell（systemd-run / setsid）在 3 秒后执行 |

## 面板地址切换

- 任务执行中 Agent 断线，重连后面板会重发；同一个任务已发出 3 次仍没完成（Agent 反复重启，比如内存不够）就标为失败，不再重发。
- `agent.panel_switch`：先用凭据请求新地址的 `/api/agent/v1/ping`，通过后切换，旧地址存入 `fallback_panel_urls`（最多 3 个）。90 秒内没从新地址连上就自动换回。
- 连续 4 次连不上当前地址时，轮流尝试备用地址。
- 面板“Agent 通信地址”（`internal/agentaddr`）分三步：确认地址指向本面板 → 先切一台在线服务器并等它连回 → 逐台切换其余服务器，离线的在重连时补发。全部完成才保存设置。
- 该地址的主机与面板地址不同时，只放行 Agent 接口，其他请求 404。面板地址仍接受 Agent 连接。
