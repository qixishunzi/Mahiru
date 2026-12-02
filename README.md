<p align="center">
  <img src="internal/branding/default.png" width="128" alt="Mahiru">
</p>

<h1 align="center">Mahiru</h1>

<p align="center">多服务器代理面板 · 内嵌 Xray · 一个面板管完节点、用户和订阅</p>

<p align="center">
  <a href="https://github.com/qixishunzi/Mahiru/releases"><img src="https://img.shields.io/github/v/release/qixishunzi/Mahiru?color=a3802f" alt="release"></a>
  <a href="https://github.com/qixishunzi/Mahiru-Agent"><img src="https://img.shields.io/badge/agent-Mahiru--Agent-7a6a55" alt="agent"></a>
</p>

## 能做什么

- 节点：VLESS（REALITY / Vision / XHTTP）、VMess、Trojan、Shadowsocks（含 2022）、Hysteria 2、SOCKS5、HTTP
- 用户与套餐：流量、到期、限速、连接数、设备数，用完即断
- 订阅：Clash / Mihomo、sing-box、Surge、Loon、Quantumult X、Shadowrocket、v2rayN 等，自带订阅模板，也能自己上传
- 转发：端口转发、多级中转、反向隧道、落地出口
- 服务器：一键接入、在线升级、节点测速、流量监听
- 面板：在线更新、定时备份、Telegram 通知、两步验证

## 安装

```bash
curl -fsSL https://github.com/qixishunzi/Mahiru/releases/latest/download/mahiru.sh -o mahiru.sh && sh mahiru.sh
```

Debian / Ubuntu / RHEL 系（systemd）和 Alpine（OpenRC）都可以，也能装在 LXC、OpenVZ 等容器里。

默认端口 `1206`。装好后输入 `mahiru` 打开菜单，更新、改端口、重置密码、备份都在里面。

服务器在面板的 **服务器 → 添加服务器** 里一键接入。

## 更新

面板 **系统 → 在线更新**，或者：

```bash
mahiru update
```

## 开发

```bash
cd web && npm ci && npm run build && cd ..
go run ./cmd/mahiru-panel serve --config configs/panel.example.yaml
go test ./...
```

## 文档

[部署](docs/DEPLOYMENT.md) · [接口](docs/API.md) · [架构](docs/ARCHITECTURE.md) · [协议](docs/PROTOCOLS.md) · [流量计费](docs/TRAFFIC.md) · [安全](docs/SECURITY.md) · [进度](docs/ROADMAP.md)

## 许可

Agent 内嵌的是 Xray-core（MPL-2.0）的 [Mahiru 分支](https://github.com/qixishunzi/Xray-core/tree/mahiru)，改动都在这个公开分支里。内置订阅模板的来源见 [NOTICE](internal/subscription/builtin/NOTICE.md)。
