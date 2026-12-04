<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 协议

## 内核

- 只有 Xray：作者分支 `github.com/qixishunzi/Xray-core`（分支 `mahiru`），作为库内嵌在 Agent。
- 分支只加了 `app/dispatcher` 的可选准入 / 整形钩子（`SetAdmitter`），不改协议和加密。
- 能力注册表 `internal/protocol/registry.go`：前端表单和后端校验只认它，只登记验证过的能力。
- `internal/core/xray_conformance_test.go`：注册表允许的每个“协议 × 传输 × 安全层”组合都交给内嵌 Xray 构建验证。

## 入站协议

| 协议 | 认证 | 传输 | 安全层 | 说明 |
| --- | --- | --- | --- | --- |
| VLESS | UUID | RAW、WS、gRPC、XHTTP、HTTPUpgrade | TLS、REALITY | 推荐；Vision 仅 RAW；无加密只允许内部链路和回环 |
| VMess（AEAD） | UUID | RAW、WS、gRPC、HTTPUpgrade | 无、TLS | 兼容用，不推荐新建 |
| Trojan | 密码 | RAW、WS、gRPC、HTTPUpgrade | TLS、REALITY | 必须加密 |
| Shadowsocks | 密码 | RAW | — | aes-128-gcm、aes-256-gcm、chacha20-ietf-poly1305 |
| Shadowsocks 2022 | PSK | RAW | — | `2022-blake3-aes-128-gcm` / `-aes-256-gcm`；chacha20 版不支持多用户，拒绝 |
| Hysteria 2 | 密码 | QUIC | TLS | ALPN 默认 h3；可选 salamander 混淆、端口跳跃 |
| SOCKS5 | 用户名密码 | TCP 监听 | — | 按用户计流量和限制；改用户要重启 Xray |
| HTTP CONNECT | 用户名密码 | TCP | — | 不按用户计流量（未验证） |

- WireGuard 只作出站。
- 不提供：TUIC、AnyTLS、NaiveProxy、ShadowTLS、SSR、Hysteria 1、非 AEAD VMess、SS 流加密、VLESS Encryption。

## 快速创建

- 预设（`Presets`）：VLESS + REALITY（Vision 推荐 / XHTTP / gRPC）、VMess（WS / TCP）、Trojan + TLS、SS 2022、SS aes-256-gcm、Hysteria 2、SOCKS5、HTTP。
- 端口、REALITY 密钥和 Short ID、SS 2022 密钥保存时生成。
- REALITY 目标站默认用自己的域名：新建节点选好服务器后，向导让这台服务器探测面板知道的域名（面板域名、DNS 记录、证书域名，`POST /inbounds/reality-targets`），自动选最合适的：能用（TLS 1.3）、支持 HTTP/2 优先，其次解析到本服务器的（入站也在 443 时跳过，避免回环），再按延迟。一个都不能用或探测失败时，从 `RealityTargets` 随机选大站，并在向导里提示。手动「换一个」或「用自己的域名」选过后不再自动替换。
- Trojan / Hysteria 2 自动拿证书（`POST /inbounds/auto-certificate`）：有可信证书就用，没有就自签，客户端固定指纹。

## 安全层

| 安全层 | 说明 |
| --- | --- |
| TLS | 证书来自证书管理；SNI、ALPN、最低版本可配 |
| REALITY | VLESS、Trojan |
| Vision | `xtls-rprx-vision`；被限速的连接自动关 splice |
| uTLS 指纹 | 写进订阅，默认 `chrome` |
| 证书固定 | 服务器之间对自签证书用 `pinned_cert_sha256`；只“跳过验证”不固定会被拒绝 |
| 外部 TLS | `share_overrides.tls = external`：TLS 在前面的 CDN / 反代终止；仅 WS、HTTPUpgrade、XHTTP、gRPC |

REALITY 回落限速：没通过认证的连接（探测、蹭流量）前 1 MiB 不限，之后 512 kbit/s；`security.reality.fallback_limit_kbps` 可改，负数不限。

防止 REALITY 被盗用（`security.reality.guard`，默认开；不传等于开，只有显式 `false` 才关；升级时已有的 REALITY 节点由迁移 10 自动打开）：REALITY 会把没通过认证的连接原样转给目标，不管客户端发的是哪个 SNI。目标在 CDN 后面时（包括用自己的域名），别人就能拿这个端口去连同一 CDN 上的任意网站。开启后，REALITY 的目标改成一个只有本机能连的专用 Tunnel（抽象 Unix 套接字 `@mahiru-guard-<入站 tag>`，不占端口）。Tunnel 嗅探 TLS SNI：只有 `server_names` 里的域名会被转到真正的目标，其它 SNI 或非 TLS 流量直接阻断。路由规则排在所有规则最前面，出站 `mahiru-guard-direct` / `mahiru-guard-block` 为保留 tag。

## 用户级能力

适用 VLESS、VMess、Trojan、Shadowsocks、Hysteria 2、SOCKS5。

| 能力 | 做法 |
| --- | --- |
| 流量统计 | Xray 用户计数器，进程内读取清零 |
| 热增删 | `proxy.UserManager`，别的用户不断线（SOCKS5 除外） |
| 用户限速 | 准入钩子 + 令牌桶，同一用户本机所有连接共享 |
| 节点总限速 | 节点所有用户合计 |
| 连接数 | 超了拒绝新连接；调低后多出的现有连接立即断开 |
| 设备数 | 不同来源 IP 数；断开后保留 60 秒；调低后多出的设备立即断开 |
| 流量用完 | 逐字节扣预算，用完当场断开 |
| 到期 | Agent 每秒检查，到期即断 |
| 封禁 / 停用 | 面板下发新状态，Agent 热移除用户 |

- 限制只在单台服务器内生效，不跨服务器合并。

## 路由条件

- 域名（完整 / 后缀 / 关键词 / 正则）、IP / CIDR、GeoIP / GeoSite、ASN（规则集实现）。
- 网络、端口、来源 IP / 端口、入站标签、用户。
- 嗅探协议：http、tls、quic、bittorrent。
- 代理流量默认不能访问私有 / 回环地址。

## 订阅客户端

来源 `internal/subscription/format/format.go` 的 `Clients`，共 13 个。✗ = 过滤，原因写进预览和 `X-Mahiru-Warnings`。

| 客户端 | VLESS | REALITY | XHTTP | VMess | Trojan | SS / 2022 | Hy2 | WG | 客户端链 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Mihomo、Clash Verge Rev | ✓ | raw、grpc、xhttp | ✓（不含上下行分离、XMUX） | ✓ | ✓ | ✓ / ✓ | ✓ | ✓ | dialer-proxy |
| Clash | ✗ | ✗ | ✗ | ✓ | ✓ | ✓ / ✗ | ✗ | ✗ | ✗ |
| Stash | raw、ws、grpc | raw | ✗ | ✓ | ✓ | ✓ / ✓ | ✓ | ✓ | ✗ |
| sing-box | ✓ | raw、grpc | ✗ | ✓ | ✓ | ✓ / ✓ | ✓ | ✓ | detour |
| Surge | ✗ | ✗ | ✗ | raw、ws | raw、ws | ✓ / ✓ | ✓ | ✗ | underlying-proxy |
| Loon | raw、ws | raw | ✗ | ✓ | ✓ | ✓ / ✓ | ✓ | ✗ | ✗ |
| Quantumult X | raw、ws | ✗ | ✗ | ✓ | ✓ | ✓ / ✗ | ✗ | ✗ | ✗ |
| Shadowrocket、v2rayN、v2rayNG、URI、Base64 | ✓ | raw、grpc、xhttp | ✓ | ✓ | ✓ | ✓ / ✓ | ✓ | ✗ | ✗ |

- 支持 REALITY 的客户端都支持 Vision。
- Xray 26.7.11 起服务端默认拒绝旧版本号的 REALITY 客户端，26.9.9 起还要求 X25519MLKEM768：面板给 REALITY 入站写 `minClientVer: "1.8.2"`，Mihomo 订阅的 `reality-opts` 带 `support-x25519mlkem768: true`。两项都用 Mihomo 1.19.34 对 Xray 26.11.9 实测。
- 订阅里的节点名前加国旗（按节点或服务器的国家代码），已有国旗的不重复加。
- Hy2 混淆只有 Mihomo、sing-box、URI 类支持。
- SOCKS / HTTP 全部可用。
- uTLS、ECH、Mux、端口跳跃不支持时省略，不过滤节点。
- 未经真机验证：Surge 的 TUIC、Stash 的 Hy2 认证字段、Loon 参数名、Quantumult X 的 VLESS、Mihomo 的 `hop-interval`、分享链接的 SS 2022 多用户写法（ROADMAP 标“未验证”）。

## 配置文件模板

- 每个订阅按格式各选一个（`subscriptions.template_ids`），不在套餐里选。

| 格式 | 客户端 |
| --- | --- |
| `clash` | Mihomo、Clash、Stash |
| `singbox` | sing-box |
| `surge` / `loon` / `quanx` | Surge / Loon / Quantumult X |

- 两种模板：`rules`（生成器套用分组、规则、DNS）、`file`（完整配置文件，节点写进去）。
- `rules` 模板里的 `GEOSITE` 规则和非国家的 `GEOIP` 规则（`private`、`telegram`…）：Mihomo 直接用；Surge、Loon、Stash、Quantumult X 读不了 geo 代码，sing-box 每条都要规则集，于是改成面板提供的列表 `/rules/geosite-<代码>.<格式>`、`/rules/geoip-<代码>.<格式>`（Surge / Loon 文本、Stash YAML、Quantumult X `filter_remote`、sing-box `source` 规则集），内容来自面板给 Agent 的 geosite.dat / geoip.dat。以前这些规则在这几个客户端被丢弃，流量落到兜底分组。Clash 原版没有规则集，仍然丢弃。
- 默认分流模板（`默认分流模板`）：AI、流媒体与服务器快速规则同一份清单（`internal/sitelists`），Telegram 另有 IP 段（它的 App 直接连 IP）。已有安装启动时补上新加的行（每个版本一次，管理员自己加的行保留）。
- 管理员模板可设 `user_visible` 给用户选；用户上传的模板只自己可用。
- 安全限制见 SECURITY。
