# 开放 Agent Skills（SKILL.md）

> **Stable**：成员技能目录、开放 Agent Skills 规范（`SKILL.md` YAML frontmatter + `scripts/` + `references/`）、渐进披露 `INDEX.md`、技能库启停/编辑/复制，以及向后兼容旧 `skill.json`。  
> 注：旧版实验性 `SkillOpt` 自进化闭环已在架构收敛中移除。

## 技能目录结构

每个成员的技能位于其工作区 `skills/` 目录下，支持开放 **Agent Skills** 目录规范（同时也完全兼容原有的 `skill.json`）：

```text
<workspace>/skills/<skillId>/
├── SKILL.md          # 必需：YAML frontmatter 元数据 + Markdown 操作规范
├── skill.json        # 可选：旧版元数据（与 SKILL.md frontmatter 兼容并存）
├── scripts/          # 可选：配套脚本（自动纳入渐进披露索引）
└── references/       # 可选：参考资料与模板（按需读取）
```

标准 `SKILL.md` Frontmatter 示例：

```markdown
---
name: 代码安全审查
description: 审查 Go/TypeScript 变更中的权限边界、注入与并发竞争风险
version: 1.0.0
category: engineering
icon: 🛡️
allowed-tools: [read, search_files]
---

# 代码安全审查

1. 优先检查鉴权中间件、路径穿越与并发读写...
```

## 技能库与 API

- 前端入口位于「知识」工作台的「技能库」页签（`/knowledge?tab=skills`，旧路径 `/skills` 自动重定向），支持跨成员聚合筛选、启停、删除、跳转编辑或复制给其他成员。
- 成员技能 API：
  - `GET / POST /api/agents/:id/skills`
  - `PATCH / DELETE /api/agents/:id/skills/:skillId`
  - 正文读写：`/api/agents/:id/files/skills/:skillId/SKILL.md`

## 技能如何进入模型上下文（渐进披露）

Runner 仅将轻量级 `skills/INDEX.md` 摘要注入稳定的系统提示词前缀（配合 Prompt Caching 跨轮复用），不会把所有 `SKILL.md`、`scripts/` 与 `references/` 全量塞进每轮上下文。模型识别到任务匹配某技能后，再通过 `read` 按需读取对应 `SKILL.md` 或 `references/` 文件。

因此：

- `enabled=false` 的技能不会出现在 `INDEX.md` 中；
- 修改 `SKILL.md` 后在下一轮对话立即生效；
- 技能文本不提升工具权限，真正动作仍由工具完成并受全局/成员 `ToolPolicy` 与审批约束；
- 复制技能时会保留元数据与 `SKILL.md` 正文，目标成员同 ID 已存在时会拒绝覆盖。

## 常见排查

- **技能未显示**：检查目录内是否存在合法 `SKILL.md`（带 frontmatter 或正文）或 `skill.json`。
- **模型未触发技能**：确认技能处于启用状态且 `description` 足够清晰，以便 `INDEX.md` 引导按需加载。
- **技能可描述但无法执行**：检查所需工具（含 MCP 工具）是否已注册、是否被策略 `deny` 或等待审批。
