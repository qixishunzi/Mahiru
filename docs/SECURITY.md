<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 安全

## 底线

- 没有默认管理员和默认密码：首次启动走初始化向导（或 `mahiru-panel admin create`）。向导要求设置链接里的一次性令牌（`<数据目录>/setup-token`，0600，常量时间比较），没有链接的人打不开；第一个管理员建好后令牌删除。
- `database.json` 里的 PostgreSQL 连接串含密码，文件权限 0600；连接失败的报错里密码会被替换掉。
- 代码里没有写死的密钥。
- 不执行任意远程命令：Agent 只跑 `agentproto` 定义的结构化任务。
- 敏感接口全部要认证。
- 不建开放代理：无认证 SOCKS / HTTP 入站必须限定来源 CIDR。
- 密码、Token、私钥、订阅 Token、代理凭据不进日志（`pkg/redact`）。
- 敏感字段加密存储（`pkg/secret`）。
- 外部 URL 一律经 `pkg/safehttp`。
- 没有开放注册。

## 登录

| 项 | 做法 |
| --- | --- |
| 密码 | Argon2id（64 MiB、t=3、p=2），PHC 格式；参数升级后登录时重哈希 |
| 会话 | 32 字节随机 Token，库里只存 SHA-256；管理员 12 小时，用户 30 天 |
| Cookie | `HttpOnly`、`SameSite=Lax`；HTTPS 时 `Secure` |
| CSRF | 会话自带 CSRF Token（登录接口在 JSON 里返回 `csrf_token`）；写请求必须带一致的 `X-CSRF-Token`；跨域 `Origin`、`Sec-Fetch-Site: cross-site` 直接拒绝 |
| TOTP | 密钥加密；同一验证码 90 秒内不能重用；10 个恢复码只存哈希 |
| 限流 | 按 IP 和用户名双重令牌桶，管理员、用户、统一登录共用；记登录日志 |
| 登录请求 | 必须是 `application/json`，跨站表单无法登录；停用、封禁的用户与密码错误同样回答 |
| 人机验证 | 可选 Turnstile，查账号前校验；`MAHIRU_DISABLE_CAPTCHA=1`（仅环境变量）用于填错密钥后恢复 |
| API Token | `mht_` 前缀，只存 SHA-256；scope、过期、吊销、来源 CIDR、限频；只有本人或用会话登录的超级管理员能轮换 / 吊销，轮换不能扩大 scope |
| 邀请 | 管理员生成一次性链接（最长 30 天，令牌加密存储）；公开接口按 IP 限速；无效 / 已用 / 过期都返回 404 |

## 权限

- 权限：`<资源>:<read|write>`，加动作权限 `servers:exec_task`、`certificates:read_key`、`backups:restore`、`traffic:monitor`。
- 内置角色：`super_admin` 全部；`ops_admin` 网络与运维；`user_admin` 用户、套餐、订阅；`observer` 只读，不含密钥。
- 管理端和用户端分开 Cookie、中间件、路由；用户会话进不了 `/api/v1/admin`。
- 用户端只能看自己的资源，自助功能受套餐权限约束。
- 别人订阅的链接、预览、按用户渲染模板需要 `users:credentials`（自己的订阅除外）。
- 短链 16 位、按 IP 限速（不存在的也计数）。
- 面板地址、订阅地址、Agent 地址按主机名比较（忽略大小写、端口和结尾的点）。
- 首次初始化在 PostgreSQL 上加锁，不会同时建出两个管理员。

## 密钥

- 主密钥：`MAHIRU_SECRET_KEY`（base64 32 字节），没有就生成 `<数据目录>/secret.key`（0600）。
- `pkg/secret`：AES-256-GCM，随机 nonce，带版本号，可轮换。
- 加密字段：

| 类别 | 字段 |
| --- | --- |
| 账号 | TOTP 密钥、邀请令牌、订阅 Token |
| 代理 | 用户凭据、内部链路凭据、REALITY 私钥、SS 2022 密钥、出站代理参数、外部节点、外部订阅 URL |
| 网络 | WireGuard 私钥和预共享密钥、WARP 令牌 |
| 证书与域名 | TLS 私钥、DNS 服务商凭据 |
| 其他 | 通知渠道、Turnstile Secret Key、系统设置里的 Telegram / SMTP / 备份（含 S3、R2、WebDAV、Google Drive 凭据） |

- API 输出里 secret 字段显示 `******`；提交原样 `******` = 不改。
- 备份包含主密钥，可用独立口令加密；备份文件要像主密钥一样保管。

## 输入与网络

| 风险 | 做法 |
| --- | --- |
| SQL 注入 | 只用参数化查询；排序 / 过滤字段白名单 |
| XSS | 不用 `v-html`；CSP、`X-Frame-Options: DENY`、`nosniff`、`Referrer-Policy` |
| SSRF | `safehttp` 拨号时检查解析后的 IP，拒绝私有 / 回环 / 链路本地 / 保留地址；重定向 ≤ 3、响应 ≤ 10 MiB、超时 15 秒；不走环境代理 |
| 路径穿越 | `pkg/safepath` |
| 上传 | 限大小和类型；证书、规则集、备份都校验格式 |

- 只有两处允许私有地址：检测面板自己的地址、管理员配的备份存储；通知渠道（Webhook、Bark、SMTP）需要单独打开 `allow_private`。
- ACME 的 CA 地址必须是公网 `https://`，请求同样经安全拨号。
- 已保存的密钥只在目标地址不变时沿用：改了 Telegram `api_base`、SMTP 主机、Bark 服务器、Webhook 地址、WebDAV / S3 地址就要重新填密钥。
- Nginx 网站：域名、上游、根目录、路径、ACL 全部按严格格式校验，名称不写入配置；Agent 写入前再检查一遍，拒绝 `include`、`*_log`、`load_module`、`alias`、脚本模块等指令，证书只能在自己的目录。

## 真实 IP

- `internal/realip` 统一取得访客 IP，gin 自己不信任任何转发头。
- 只有来自本机 / 内网代理、Cloudflare 官方网段（每天更新）、管理员填写的 CDN 回源网段的请求头才采信；直接访问的人伪造 `X-Forwarded-For`、`CF-Connecting-IP` 等无效。
- 本机反代后面再接 CDN 时，只有反代记录的上一跳是 CDN 才采信 CDN 头。
- `X-Forwarded-Proto` 同样只信这些代理；Agent 明文连接的“本机”判断看真实连接地址。

## 订阅模板

- 模板（含用户上传的）只当数据，不执行。
- 单个 ≤ 512 KB；YAML 展开后限节点数和 4 MiB 文本（防别名放大），嵌套 ≤ 64 层；生成结果 ≤ 16 MiB。
- 节点筛选正则先用 Go 语法；不支持的用 regexp2，单次匹配超时 20 ms；每次生成最多 256 个筛选式、32 个先行断言，整体 2 秒，超出就报错。
- 用户的模板只用于本人订阅，别人看不到也选不了。
- 从 URL 拉模板只限管理员，走 `safehttp`。
- `text/template` 只有受限函数，限时、限输出，不允许对数字 `range` 和超过 10000 的数字，只有管理员能写。

## Agent

- 主动连面板，不开管理端口。
- 注册、WebSocket、轮询必须 HTTPS（期望状态里有凭据和私钥）；本机回环例外；实验环境可开 `allow_insecure_agent`。
- 注册令牌一次性，默认 30 分钟；凭据只存哈希；可轮换、可吊销（立即断开）。
- 任务白名单；下载内容校验 SHA-256。
- 流量上报只计入本服务器的节点、转发规则和出站；别的服务器的伪造条目丢弃。
- 切换面板地址时不允许从 `https` 降到 `http`（回环除外），探测不跟随重定向。
- systemd 只给 `CAP_NET_ADMIN`、`CAP_NET_BIND_SERVICE`、`CAP_NET_RAW`，开 `ProtectHome`、`PrivateTmp`。
- Xray 分支源码公开（<https://github.com/qixishunzi/Xray-core/tree/mahiru>），`go.mod` 固定提交。
- 自签证书节点让客户端固定指纹；不支持固定的订阅格式只能跳过校验，有中间人风险。

## 隐私

- 默认不记访问目标和内容；Xray 访问日志关闭。
- 代理流量不能访问私有 / 回环地址。

流量监听（可选，按服务器开）：

- 记：目标域名或 IP、端口、网络、嗅探协议、字节数，按小时汇总。
- 实时：开启的服务器每 5 秒上报正在进行的连接（目标、用户、客户端 IP、节点、出站、已用字节），只推给有 `traffic:monitor` 的管理员，不落库。
- 不记：URL、请求和通信内容。
- 开关和查看要 `traffic:monitor`（内置只有超级管理员）；开关写审计。
- 默认保留 7 天；默认在用户中心提示（`monitor_notice`，关了由运营者自己告知）。
- 开启的服务器关闭 splice，否则字节计不到。

## 日志与审计

- `pkg/redact` 按字段名脱敏（`password`、`token`、`secret`、`private_key`、`credential`、`uuid`、`psk`、`webhook_url`、`device_key` 等，含嵌套）。
- 文本里也脱敏：私钥 PEM、订阅 Token、Bearer、`key=value` 密码、代理链接凭据。
- 审计：操作者、对象、时间、脱敏后的变更、结果、IP。
