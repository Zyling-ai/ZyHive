# 引巢 · ZyHive

> 自托管的 AI 团队操作系统：以团队为核心，把 AI Agent 组织为有身份、记忆、工具、工作区和协作关系的成员。

[![CI](https://github.com/Zyling-ai/ZyHive/actions/workflows/ci.yml/badge.svg)](https://github.com/Zyling-ai/ZyHive/actions/workflows/ci.yml)
[![Version](https://img.shields.io/badge/version-26.12.6v1-brightgreen.svg)](CHANGELOG.md)
[![License: AGPL-3.0](https://img.shields.io/badge/License-AGPL_v3-blue.svg)](LICENSE)
[![Go 1.25+](https://img.shields.io/badge/Go-1.25+-00ADD8.svg)](go.mod)

当前事实基线是 `26.12.6v1`。ZyHive 面向个人、小团队和可控环境中的单机自托管部署；它不是多租户 SaaS、企业级高可用平台或关键业务连续性方案。完整能力状态与边界见[功能状态](docs/reference/feature-status.md)。

## 快速开始

支持 macOS / Linux 的 `amd64` 与 `arm64`：

```bash
curl -fsSL https://install.zyling.ai/install | bash
```

安装器会下载当前正式 Release、校验 SHA-256、生成权限为 `0600` 的配置，并在可用时注册 systemd 或 launchd 服务。安装结束后按终端输出打开访问地址并保存管理员 Token。

继续阅读：[完整安装说明](docs/getting-started/installation.md) · [创建第一个团队](docs/getting-started/first-team.md)

## 你可以用它做什么

- **主流 Harness 级交互体验**：支持流式对话实时停止（`Esc` / 停止按钮，保留已生成内容）、悬浮 `/` 斜杠指令（`/compact` 手动上下文压缩、`/think`、`/doc`、`/table`、`/status` 等）、终端风格 `↑` 历史指令回溯、始终可见的折叠深度思考流、对话内高风险操作实时审批卡、`edit` 统一 Diff 预览与代码块一键复制；
- **5 大收敛工作台与 6 套中国企业部门模板**：围绕 `工作台`、`数字团队`、`自动化与接入`、`企业知识`、`平台治理` 组织协作（旧路径全兼容重定向），内置综合行政人力、财务法务内控、销售客服、外贸供应链、研发 IT 运维、品牌新媒体 6 大部门一键部署（含岗位职责、安全边界与 SOP 技能）及企业 4 步上线清单；
- **国产合规与前沿多模型引擎 + 自动容灾**：原生支持 DeepSeek、阿里通义千问、火山方舟（豆包）、智谱 GLM、Kimi、MiniMax、硅基流动与企业内网 Ollama/vLLM，以及 Anthropic、OpenAI（Responses API）、Google Gemini；支持主备模型自动故障转移（Failover）、Prompt 缓存命中统计与人民币（`¥`）/美元（`$`）估算费用切换；
- **传统企业系统双向升级接入**：
  - **下行（AI 调企业系统）**：零代码配置 HTTP 业务连接器（自动挂载为 `biz__<id>` 工具，支持内网放行、`group:biz` 权限策略、人工审批与审计）及双向 MCP Client/Server；
  - **上行（现有系统调 AI）**：提供 OpenAI 兼容企业网关（`GET /v1/models`、`POST /v1/chat/completions`）与事件 Webhook（`POST /api/webhooks/trigger/:agentId`），让 ERP/CRM/OA/宜搭/简道云零改造接入数字员工；
  - **企业办公渠道**：原生支持**企业微信（AES-256-CBC 加密回调）**、**钉钉（HMAC-SHA256 签名回调）**、**飞书（免公网长连接）**、Telegram 与严格隔离的公开网页客服；
- **持久化运行引擎与岗位权限治理**：基于零 CGO 纯 Go SQLite（WAL）持久化 Run / Step / Checkpoint，支持重启恢复、耗时瀑布图与 OTel Trace 导出；内置 4 档企业岗位权限预设（`readonly` 只读咨询 / `office` 办公文秘 / `business` 业务集成 / `coding` 研发运维）、`allow`/`deny`/`ask` 实时审批与全量审计。

这些能力并非都在所有配置下自动可用：模型、外部渠道和 MCP 服务需要相应凭据或地址。实验性的 `aiteam`、`SkillOpt` 与 `ACP` 模块已在架构收敛中移除，聚焦核心 AI 团队操作系统能力；完整边界见[功能状态](docs/reference/feature-status.md)。

## 按角色阅读

- **第一次使用**：[安装](docs/getting-started/installation.md) → [核心概念](docs/getting-started/concepts.md) → [第一个团队](docs/getting-started/first-team.md)
- **日常管理员**：[文档中心](docs/README.md) · [功能状态](docs/reference/feature-status.md) · [备份与变更](CHANGELOG.md)
- **开发者与集成方**：[开发与接口文档](docs/README.md#开发者与集成方) · [Agent CLI](docs/developer/api-and-cli.md)
- **评估者与决策者**：[稳定性与风险边界](docs/reference/feature-status.md) · [开源与商业边界](docs/governance/commercial-boundaries.md) · [优化路线](docs/archive/roadmaps/optimization-roadmap-2026-2027.md)

## 发布与安全边界

正式发布采用 Draft-first 门禁：四个平台的安装与更新验证、备份恢复、健康回滚、SBOM、签名、构建来源和可复现构建全部通过后才公开。安装器默认校验同源 `SHA256SUMS`；如本机已安装 `cosign`，可下载脚本后使用 `--verify-signature` 开启失败即停止的发布者身份验证，详见[安装说明](docs/getting-started/installation.md#严格签名验证可选)。

`26.12.6v1` 仍接受若干明确风险，包括单机架构、非高可用、管理员 Token 模式和部分功能依赖第三方服务。详见[Accepted Risk](docs/reference/feature-status.md)。

## 开发

完整构建必须先构建并同步前端嵌入资源：

```bash
cd ui
npm ci
cd ..
make build
```

运行质量门禁：

```bash
make check
```

Go 版本以 [`go.mod`](go.mod) 为准，当前为 `1.25.10`。不要用裸 `go build` 替代 `make build` 生成面向用户的完整二进制。

## 许可证

ZyHive 使用 [GNU AGPL-3.0](LICENSE)。通过网络提供修改版交互服务时，应向对应用户提供获取相应源代码的明确方式。部署、配置、培训、运维和定制服务可以收费；详见[开源、服务与客户定制边界](docs/governance/commercial-boundaries.md)。
