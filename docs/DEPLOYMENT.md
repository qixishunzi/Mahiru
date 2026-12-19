<p align="center"><img src="../internal/branding/default.png" width="72" alt="Mahiru"></p>

# 部署

## 安装

需要 root，systemd 或 OpenRC。已测：Debian 12 / 13、Ubuntu 22.04 / 24.04、Rocky / AlmaLinux 9、Fedora 41、Alpine（OpenRC），以及 LXC 容器里的 Debian 13 和 Alpine（CI 每次实测，非特权容器）。

```bash
curl -fsSL https://github.com/qixishunzi/Mahiru/releases/latest/download/mahiru.sh -o mahiru.sh && sh mahiru.sh
```

Alpine 没有 bash 和 curl 时先 `apk add curl`；脚本用 `sh` 启动后会自己装 bash、iproute2、coreutils、su-exec。

容器（LXC、OpenVZ 等）：

- systemd 单元去掉需要命名空间的沙箱选项（`ProtectSystem`、`PrivateTmp` 等），否则服务起不来；文件数上限按容器允许的值。
- Alpine 用 OpenRC：面板以 `mahiru` 用户运行并只带绑定低端口的权限；在线更新由 `mahiru-update` 服务轮询请求文件（systemd 下是 `mahiru-update.path`）。
- 容器里没有权限或内核模块的功能（nftables、WireGuard、tc）在服务器详情里显示为不可用，转发只提供用户态引擎。

选“安装面板”。安装脚本会：

- 从 GitHub Release 下载面板和 Agent（UPX 压缩的静态二进制），按 `SHA256SUMS` 校验；
- 创建 `mahiru` 系统用户、配置文件和 systemd 单元（Alpine 为 OpenRC 服务）；
- 启动面板，打印一次性的设置链接。

打开设置链接走初始化向导：选数据库（SQLite 或 PostgreSQL）、设管理员用户名和密码、面板名称、图标和地址。完成后直接登录，链接作废。链接忘了用 `mahiru info` 再看。只有拿着链接的人能初始化，面板对外开放也不怕被别人抢先。

选 PostgreSQL 时面板会先测试连接，写入 `<数据目录>/database.json` 后自动重启，向导接着往下走。设置了 `MAHIRU_DB_*` 环境变量时以环境变量为准。

想跳过向导，安装时加 `--username NAME`：直接创建管理员，随机密码只显示一次。

端口默认 1206，被占用时换成随机空闲端口。开了 firewalld / ufw 或云安全组的，记得放行。

安装模式：

| 模式 | 适用 | 说明 |
| --- | --- | --- |
| `selfsigned`（默认） | 没有域名 | 面板自带 HTTPS（自签名证书，10 年）。Agent 按证书指纹校验，浏览器会提示不受信任 |
| `proxy` | 有域名 | 面板只监听 `127.0.0.1:端口`，由 Nginx / Caddy 提供 HTTPS，见[反向代理](#反向代理) |
| `http` | 仅测试 | 不加密，并允许 Agent 用 HTTP |

非交互：`mahiru install --mode selfsigned|proxy|http [--port N] [--host IP] [--url URL] [--username NAME] -y`。

环境变量：

| 变量 | 作用 |
| --- | --- |
| `MAHIRU_REPO` | 面板发布仓库，默认 `qixishunzi/Mahiru` |
| `MAHIRU_AGENT_REPO` | Agent 发布仓库，默认 `qixishunzi/Mahiru-Agent`（装它的最新发布） |
| `MAHIRU_VERSION` | 面板版本，默认最新 |
| `MAHIRU_GH_PROXY` | GitHub 下载加速前缀，结尾带 `/` |
| `MAHIRU_FROM` | 从本地目录安装（见[从源码构建](#从源码构建)） |

上次卸载时保留了数据的，重新安装会沿用管理员、节点、用户、端口和证书，已装的 Agent 不用重装。

安装后输入 `mahiru` 打开菜单，或直接用子命令：

| 子命令 | 作用 |
| --- | --- |
| `mahiru info` | 版本、状态、地址、证书指纹、Agent 版本、管理员 |
| `mahiru start` / `stop` / `restart` | 启停 |
| `mahiru log` | 日志 |
| `mahiru url URL` | 改面板公网地址 |
| `mahiru help` | 全部用法 |

### 文件位置

| 路径 | 内容 |
| --- | --- |
| `/etc/mahiru/panel.yaml` | 配置 |
| `/var/lib/mahiru` | 数据库、主密钥、证书、备份 |
| `/var/log/mahiru` | 日志 |
| `/usr/share/mahiru/agent-binaries` | 发给服务器的 Agent 程序和 `VERSION` |

### 配置

示例：`configs/panel.example.yaml`。环境变量优先于文件。

| 键 | 环境变量 | 默认 |
| --- | --- | --- |
| `listen` | `MAHIRU_LISTEN` | `:1206` |
| `data_dir` | `MAHIRU_DATA_DIR` | `/var/lib/mahiru` |
| `public_url` | `MAHIRU_PUBLIC_URL` | 空（安装脚本设置） |
| `secret_key` | `MAHIRU_SECRET_KEY` | 空则生成 `<data_dir>/secret.key` |
| `trusted_proxies` | `MAHIRU_TRUSTED_PROXIES`（逗号分隔） | 空 |
| `database.driver` | `MAHIRU_DB_DRIVER` | `sqlite`（可选 `postgres`） |
| `database.dsn` | `MAHIRU_DB_DSN` | `<data_dir>/mahiru.db` |
| `tls.cert_file` / `key_file` | `MAHIRU_TLS_CERT` / `MAHIRU_TLS_KEY` | 空 |
| `log.level` / `log.file` | `MAHIRU_LOG_LEVEL` / `MAHIRU_LOG_FILE` | `info` / 空（stdout） |
| `agent.binary_dir` | `MAHIRU_AGENT_BINARY_DIR` | `<data_dir>/agent-binaries` |
| `agent.geodata_url` | `MAHIRU_GEODATA_URL` | 空（Loyalsoldier/v2ray-rules-dat） |

其余键（会话时长、注册令牌有效期、订阅路径等）见示例文件。健康检查：`GET /healthz`、`GET /readyz`。

### 添加服务器（Agent）

在面板“服务器 → 添加服务器”复制命令，到服务器上以 root 运行：

```bash
command -v curl >/dev/null || apk add -q curl; f="$(mktemp)" && curl -fsSL https://panel.example.com/install-agent.sh -o "$f" && sh "$f" --panel https://panel.example.com --token <一次性令牌>; rm -f "$f"
```

脚本先下载到临时文件再用 `sh` 运行：Alpine 默认没有 bash，脚本会自己装。systemd 和 OpenRC 都支持，容器里同样可装。

自签名模式下命令会带 `--pinnedpubkey` 和 `--pin`。Agent 内嵌 Xray，不另装 xray。之后用 `mahiru-node`：

| 子命令 | 作用 |
| --- | --- |
| `mahiru-node status` | 版本、状态、面板地址、服务器 ID |
| `mahiru-node update` | 从面板下载 Agent 更新，失败回滚（也可在服务器页一键升级） |
| `mahiru-node restart` / `start` / `stop` / `log` | 启停、日志 |
| `mahiru-node register --token T` | 重新注册 / 换绑服务器 |
| `mahiru-node uninstall [--purge] [-y]` | 卸载，默认保留数据 |

## 更新

```bash
mahiru update                    # 更新到最新
mahiru update --version v1.2.3   # 指定版本
mahiru update --force            # 重新安装当前版本
```

流程：备份数据库 → 下载校验 → 替换 → 重启；新版本起不来就回滚。然后静默地把发给服务器的 Agent 程序更新到 Mahiru-Agent 的最新发布（不写进更新日志），服务器页会提示哪些服务器可以升级。单独更新 Agent 程序用 `mahiru agents`。

### 在线更新

在“系统 → 在线更新”点按钮即可，不用登录服务器。

面板不以 root 运行，它只把请求写到 `<data_dir>/update/request`，由 `mahiru-update.path` 触发 `mahiru-update.service` 以 root 执行：

| 请求值 | 执行 |
| --- | --- |
| `latest` | `mahiru update` |
| `vX.Y.Z` | `mahiru update --version vX.Y.Z` |
| `agent` | 重新安装最新 Agent 程序（`mahiru agents --force`，页面不再提供） |
| `reinstall` | 重新安装当前发布（`mahiru update --force`） |

面板已是最新时，按钮变成“重新安装”。输出（只有面板的步骤）在 `/var/lib/mahiru-update/log`，结果在 `status`，页面实时显示。这个目录只有 root 能写，面板只读；更新程序读请求时不跟随链接。

`mahiru.sh` 也从同一个发布下载，并和面板程序一起按该发布的 `SHA256SUMS` 校验；`SHA256SUMS` 优先直连 GitHub 获取，连不上才经下载加速前缀。

服务器连不上 GitHub 时：

```bash
echo 'MAHIRU_GH_PROXY=https://你的加速前缀/' > /etc/mahiru/update.env
```

## 卸载

```bash
mahiru uninstall          # 保留数据，重装时沿用
mahiru uninstall --purge  # 删除全部数据（菜单里要输入 DELETE 确认）
```

## 重置管理员密码

```bash
mahiru reset-password --username admin [--reset-2fa]
```

生成新随机密码，该管理员的会话全部失效；`--reset-2fa` 同时关闭两步验证。

## 修改端口

```bash
mahiru port 2096
```

会同步改面板地址里的端口。已装的 Agent 记的是旧地址，需要在服务器页重新生成命令重装。

## 备份

- 立即备份：`mahiru backup`，存到 `/var/lib/mahiru/backups`。更新前也会自动备份。
- 定时备份：“系统 → 备份恢复”。支持 `@daily` / `@weekly` / `@every 6h`（至少 1h）、保留份数、口令加密（Argon2id + AES-256-GCM）；本地总会保留一份，可同时备份到多个平台：S3 兼容、Cloudflare R2、WebDAV、Google Drive（Client ID / Secret + Refresh Token）、Telegram（面板机器人发给已绑定的管理员，单个文件 ≤ 50 MB）。
- 恢复：先预览（校验、解密、检查结构），确认后存为 `restore-pending.db`，面板随即自动重启并替换（systemd、Docker 会把它拉起来）；原库留在 `backups/pre-restore-*.db`。
- 备份包含主密钥 `secret.key`，恢复时一起换回；用 `MAHIRU_SECRET_KEY` 时需要自己把它设成备份时的密钥。
- 重装后恢复：初始化页“从备份恢复”（上传文件，或填入 S3 / R2 / WebDAV / Google Drive 信息从云端选一份），或在“备份恢复”上传备份、“从云端导入”后恢复。Telegram 里的备份要先下载再上传。
- PostgreSQL：备份用 `pg_dump`，恢复自己用 `psql` 导入。

## 反向代理

用 `--mode proxy` 安装，面板监听 `127.0.0.1:1206`，`trusted_proxies` 已设为本机。需要透传 WebSocket（Agent 连接用），并关闭缓冲（页面推送用 SSE）。

Nginx：

```nginx
server {
    listen 443 ssl http2;
    server_name panel.example.com;
    ssl_certificate     /path/fullchain.pem;
    ssl_certificate_key /path/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:1206;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 3600s;
        proxy_buffering off;
    }
}
```

Caddy：

```
panel.example.com {
    reverse_proxy 127.0.0.1:1206
}
```

### 真实 IP 与 CDN

“系统 → 站点设置 → 真实 IP”选择来源，下方显示面板当前识别到的 IP：

| 来源 | 读取 | 只在请求来自这些地址时采信 |
| --- | --- | --- |
| 自动（默认） | `X-Forwarded-For` / `X-Real-IP`、`CF-Connecting-IP` | 本机 / 内网代理、Cloudflare 官方网段 |
| 直连 | 连接地址 | — |
| 反向代理 | `X-Forwarded-For` / `X-Real-IP` | 本机 / 内网代理、填写的网段 |
| Cloudflare | `CF-Connecting-IP` | Cloudflare 官方网段（每天自动更新） |
| 腾讯云 EdgeOne | `EO-Connecting-IP` | 填写的回源网段 |
| 阿里云 ESA | `Ali-Real-Client-IP`（托管转换开启）、`Ali-CDN-Real-IP` | 填写的回源网段 |
| 自定义请求头 | 填写的头 | 填写的网段 |

EdgeOne、ESA 的回源网段在各自控制台“源站防护”里复制；服务器防火墙已经只放行 CDN 时，可以打开“源站只允许 CDN 访问”，不再核对来源。Cloudflare 后面再套一层本机 Nginx 也能识别。

已经装好的面板换成反代：`mahiru url https://panel.example.com`，再把 `panel.yaml` 的 `listen` 改为 `127.0.0.1:端口`、清空 `tls`，`trusted_proxies` 填代理地址，然后 `mahiru restart`。原来按自签名证书指纹连接的 Agent 需要重装。

## Docker

文件在 `deploy/docker/`（`Dockerfile`、`docker-compose.yml`）。镜像包含面板和两种架构的 Agent。

```bash
cd deploy/docker
# 先改 docker-compose.yml 里的 MAHIRU_PUBLIC_URL
docker compose up -d
docker compose exec panel mahiru-panel setup-token
```

`setup-token` 打印设置链接，打开后走初始化向导。不想用向导：`docker compose exec panel mahiru-panel init --random --public-url https://panel.example.com` 直接创建管理员并打印密码。

- 数据卷：`/var/lib/mahiru`，端口 1206，容器内是 HTTP，HTTPS 交给反向代理。
- 用 PostgreSQL：取消 compose 里 `db` 服务的注释，设 `MAHIRU_DB_DRIVER` / `MAHIRU_DB_DSN`。
- 重置密码：`docker compose exec panel mahiru-panel admin reset-password --username admin --random`。
- 更新：重新构建镜像后 `docker compose up -d`。在线更新只适用于脚本安装。

## 从源码构建

需要 Go（版本见 `go.mod`）、Node.js、git。

```bash
export GONOPROXY=github.com/qixishunzi GONOSUMDB=github.com/qixishunzi
cd web && npm ci && npm run build && cd ..
make build    # dist/mahiru-panel-linux-{amd64,arm64} + SHA256SUMS
make agent    # dist/agent/：go.mod 固定版本的 Agent + SHA256SUMS + VERSION
make docker   # 构建镜像
```

Xray 分支（`go.mod` 的 `replace`）和 Mahiru-Agent 要绕过公共模块代理直接从 GitHub 拉，所以要设上面两个变量并装 git。`go.sum` 照样校验。

用本地构建安装：

```bash
MAHIRU_FROM=$PWD/dist bash scripts/mahiru.sh install
```

### 发布

1. Mahiru-Agent 仓库推标签，发布 Agent 二进制、`SHA256SUMS`、`mahiru-node.sh`。
2. 面板 `go get github.com/qixishunzi/Mahiru-Agent@<标签>`。
3. 面板推 `vX.Y.Z` 标签，`.github/workflows/release.yml` 发布面板二进制、`SHA256SUMS`、`mahiru.sh`。

同版本修复时，先在 `CHANGELOG.md` 的对应版本下补充更新说明。标签更新后，发布流程会核对标签仍指向本次构建的提交，再更新原发布页的文件、校验和与说明。已安装同版本的面板可用 `mahiru update --force` 重新安装。

带 `-` 的标签（如 `v0.1.0-rc1`）是预发布，不算 latest。

## 升级 Agent

面板“升级 Agent”选了多台服务器时先只升级一台：等它用新程序（按 Agent 上报的程序校验和判断）重新上线、Xray 正常运行并稳定 5 秒，再同时升级其余服务器。第一台失败或 5 分钟内没有正常上线，其余服务器不会升级。进度保存在数据库里，面板重启后继续。
