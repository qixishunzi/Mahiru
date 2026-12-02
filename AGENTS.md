# AGENTS.md — Mahiru 项目 AI 编程代理规范

本文件约束所有在本仓库中工作的 AI 编程代理（以及人类贡献者）。

## 1. 项目定位

Mahiru 是一个全功能、轻量架构的代理网络管理平台（Panel + Agent）。
**轻量化的是架构和资源占用，而不是功能。** 详见 `docs/PRD.md`。

## 2. 仓库结构

| 路径 | 说明 |
| --- | --- |
| `cmd/mahiru-panel` | Panel 入口（HTTP API、内嵌前端、调度器） |
| `internal/model` | 全部 GORM 数据模型（单一来源，避免循环依赖） |
| `internal/<domain>` | 业务领域模块：服务层 + HTTP handler |
| `internal/panel` | Panel 装配：配置、路由、启动、关闭 |
| `pkg/*` | 与业务无关的可复用库（加密、ID、SSRF 安全 HTTP、限流、有理数） |
| `web` | Vue 3 + TypeScript 前端，构建产物通过 `web/embed.go` 嵌入 |
| `docs` | 设计文档，**代码变化必须同步更新** |
| `deploy` / `scripts` / `configs` | 部署、安装脚本、配置示例 |
| `tests` | 跨模块集成 / E2E 测试 |

Agent 在独立仓库 `github.com/qixishunzi/Mahiru-Agent`（`go.mod` 依赖）：`cmd/mahiru-agent` 入口、`agent` 运行时（`xrayrt` 内嵌 Xray，`limiter` 限速/限连接/限设备，`trafficmon` 流量监听）、`agentproto` Panel ↔ Agent 共享的消息、期望状态与规格类型、`forward/engine`、`balancer`、`scripts/mahiru-node.sh`。改协议时两个仓库一起改：先推 Mahiru-Agent，再在面板 `go get github.com/qixishunzi/Mahiru-Agent@<提交>`。

## 3. 硬性规则

1. **禁止伪造**：不得伪造测试结果、协议能力、流量、测速、服务器状态。无法实现的能力必须在能力注册表中如实标记为不支持。
2. **禁止 TODO 代替核心功能**：未完成的功能在 `docs/ROADMAP.md` 中标记为未完成，而不是在代码里留空函数假装完成。
3. **不得自行实现代理加密协议**：协议实现交给 Xray-core（Mahiru 分支 `github.com/qixishunzi/Xray-core`，分支 `mahiru`，以库的形式内嵌在 Agent 中）；Mahiru 只负责配置编译、生命周期、限速/限连接/限设备与能力适配。对 Xray 分支的修改只允许是**通用、可选启用的管理钩子**（如 `app/dispatcher` 的准入/整形钩子），不改动任何协议或加密实现，并保持与上游易于合并。
4. **安全**：
   - 不得在日志中输出密码、Token、私钥、订阅 Token、代理凭据。使用 `pkg/redact`。
   - 敏感字段（DNS API 凭据、TLS 私钥、代理凭据、通知渠道密钥、TOTP 密钥）必须用 `pkg/secret` 加密存储。
   - 所有外部 URL 请求必须走 `pkg/safehttp`（超时、大小限制、重定向限制、SSRF 防护）。
   - Agent 只执行 `agentproto`（Mahiru-Agent 仓库）中定义的结构化任务，不提供任意命令执行。
5. **跨服务器操作不是数据库事务**：使用版本化期望状态 + 阶段状态 + 补偿回滚。
6. **流量使用整数 Byte**，倍率使用 `pkg/ratio`（有理数），禁止浮点数参与计费。
7. **删除前检查引用**：被引用的资源在 `crud.Resource.References` 里登记引用方，`internal/crud` 删除前检查。

## 4. 编码规范

- Go：`gofmt`、`go vet`；错误必须处理或显式忽略并注释原因；日志使用 `log/slog`。
- 包之间禁止循环依赖；领域包只能依赖 `internal/model`、`agentproto`、`pkg/*` 和更底层的领域包。
- 数据库 ID 使用 `pkg/id` 生成的带前缀稳定 ID（如 `srv_…`、`usr_…`）。
- JSON 字段命名使用 `snake_case`。
- API 响应：成功 `{"data": …, "meta": …}`；失败 `{"error": {"code", "message", "details"}}`。
- 前端：TypeScript strict，Composition API，`<script setup lang="ts">`，所有用户可见文本走 i18n。

## 5. 每完成一个模块必须

1. 编写真实代码；2. `go build ./...` 与前端 `npm run build`；3. 运行测试；
4. 检查权限边界；5. 修复问题；6. 更新 `docs/`；7. 更新 `docs/ROADMAP.md` 状态；8. 记录未解决的真实问题。

## 6. 常用命令

```bash
go build ./...                 # 编译全部
go test ./...                  # 单元测试
go vet ./...
cd web && npm ci && npm run build   # 构建前端（产物进入 web/dist 并被嵌入）
make build                     # 构建 panel（linux/amd64、linux/arm64）
make agent                     # 按 go.mod 固定的 Mahiru-Agent 版本构建 Agent 安装包（dist/agent）
# Xray 分支与 Mahiru-Agent 需绕过公共模块代理：GONOPROXY=github.com/qixishunzi GONOSUMDB=github.com/qixishunzi
```
