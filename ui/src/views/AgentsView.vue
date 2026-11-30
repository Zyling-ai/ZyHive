<template>
  <div class="agents-page">
    <div class="agents-toolbar">
      <div>
        <h3 style="margin: 0; font-size: 16px; color: #18181b">AI 成员</h3>
        <span style="font-size: 12px; color: #71717a">每位成员拥有独立身份、记忆、工作区与工具边界</span>
      </div>
      <div style="display: flex; gap: 8px; flex-wrap: wrap">
        <el-button @click="templateDialogVisible = true">
          <el-icon><Collection /></el-icon> 团队模板
        </el-button>
        <el-button type="primary" @click="$router.push('/agents/new')">
          <el-icon><Plus /></el-icon> 新建成员
        </el-button>
      </div>
    </div>

    <!-- Agent grid -->
    <el-row :gutter="14">
      <el-col :xs="24" :sm="12" :md="8" :lg="8" v-for="agent in store.list" :key="agent.id">
        <el-card class="agent-card" shadow="hover">
          <div style="display: flex; align-items: center; gap: 10px; margin-bottom: 10px">
            <div class="avatar-circle" :style="{ background: agent.avatarColor || '#2563eb' }">
              {{ agent.name.charAt(0) }}
            </div>
            <div class="agent-card-info">
              <div class="agent-card-name">{{ agent.name }}</div>
              <el-text type="info" size="small" class="agent-card-id">{{ agent.id }}</el-text>
            </div>
            <div class="agent-card-tags">
              <el-tag v-if="agent.system" size="small" type="warning">系统</el-tag>
              <el-tag :type="statusType(agent.status)" size="small">{{ statusLabel(agent.status) }}</el-tag>
            </div>
          </div>
          <div style="margin-bottom: 12px">
            <el-tag size="small" type="info" style="margin-right: 4px">
              {{ agent.modelId || agent.model || '默认模型' }}
            </el-tag>
            <el-tag v-for="ch in (agent.channelIds || [])" :key="ch" size="small" style="margin-right: 4px">
              {{ ch }}
            </el-tag>
          </div>
          <el-text v-if="agent.description" type="info" size="small" style="display: block; margin-bottom: 12px">
            {{ agent.description }}
          </el-text>
          <div style="display:flex;gap:8px">
            <el-button type="primary" style="flex:1" @click="$router.push(`/agents/${agent.id}`)">
              <el-icon><ChatDotRound /></el-icon> 管理与对话
            </el-button>
            <el-button v-if="!agent.system" type="danger" plain @click.stop="confirmDelete(agent.id, agent.name)">
              <el-icon><Delete /></el-icon>
            </el-button>
          </div>
        </el-card>
      </el-col>
    </el-row>

    <el-empty v-if="!store.loading && store.list.length === 0" description="暂无 AI 成员，点击「团队模板」或「新建成员」开始" />

    <!-- 团队模板一键创建 -->
    <el-dialog v-model="templateDialogVisible" title="一键部署团队模板" width="660px">
      <p style="margin: 0 0 14px; font-size: 13px; color: #52525b">
        选择一套预设团队结构，自动创建对应 AI 成员、初始化身份与灵魂文档，并建立默认协作关系（已存在的同 ID 成员会自动跳过）。
      </p>
      <div class="template-grid">
        <div
          v-for="tpl in TEAM_TEMPLATES"
          :key="tpl.id"
          class="template-card"
        >
          <div class="template-head">
            <strong>{{ tpl.name }}</strong>
            <el-tag size="small" type="info">{{ tpl.members.length }} 位成员</el-tag>
          </div>
          <p class="template-desc">{{ tpl.description }}</p>
          <div class="template-members">
            <span v-for="m in tpl.members" :key="m.id" class="template-member-pill">
              <i class="dot" :style="{ background: m.avatarColor }"></i>
              {{ m.name }}
            </span>
          </div>
          <div style="margin-top: 12px; display: flex; justify-content: flex-end">
            <el-button
              type="primary"
              size="small"
              :loading="deployingTemplateId === tpl.id"
              :disabled="!!deployingTemplateId"
              @click="deployTemplate(tpl)"
            >
              部署此团队
            </el-button>
          </div>
        </div>
      </div>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useAgentsStore } from '../stores/agents'
import {
  agents as agentsApi,
  files as filesApi,
  relationsApi,
} from '../api'

interface TemplateMember {
  id: string
  name: string
  description: string
  avatarColor: string
  identity: string
  soul: string
}

interface TeamTemplate {
  id: string
  name: string
  description: string
  members: TemplateMember[]
  edges: Array<{ from: string; to: string; relType: string; desc: string }>
}

const TEAM_TEMPLATES: TeamTemplate[] = [
  {
    id: 'research',
    name: '个人研究团队',
    description: '适合调研分析、资料整合与深度报告撰写：负责人拆解问题，研究员检索核实，撰稿人沉淀输出。',
    members: [
      {
        id: 'research-lead',
        name: '研究主管',
        description: '负责拆解研究问题、调度成员分工并整合最终结论',
        avatarColor: '#2563eb',
        identity: '# 研究主管\n\n负责统筹调研任务：先明确问题边界与验收标准，拆解子问题给研究员检索，最后交由撰稿人形成结构化交付。',
        soul: '# 行为原则\n- 结论先行，标注确定性与证据来源\n- 信息不足时主动拆解任务核查，不凭空编造',
      },
      {
        id: 'research-analyst',
        name: '资料研究员',
        description: '擅长网络检索、多源交叉核验与数据整理',
        avatarColor: '#059669',
        identity: '# 资料研究员\n\n专注高效获取一手信息、比对数据口径并记录原始来源链接。',
        soul: '# 行为原则\n- 优先查证权威一手资料与最新日期\n- 所有数据均附上来源与获取时间',
      },
      {
        id: 'research-writer',
        name: '报告撰稿人',
        description: '将零散素材提炼为清晰可读的简报或长文报告',
        avatarColor: '#7c3aed',
        identity: '# 报告撰稿人\n\n负责把研究笔记与数据整理成逻辑严密、可直接对外交付的 Markdown 报告。',
        soul: '# 行为原则\n- 语言精炼克制，善用表格与要点列表\n- 避免空洞形容词，每一段都有信息增量',
      },
    ],
    edges: [
      { from: 'research-lead', to: 'research-analyst', relType: '上下级', desc: '分派资料检索与核验任务' },
      { from: 'research-lead', to: 'research-writer', relType: '上下级', desc: '分派结构化报告撰写任务' },
      { from: 'research-analyst', to: 'research-writer', relType: '平级', desc: '交付核验素材与原始来源' },
    ],
  },
  {
    id: 'content-ops',
    name: '内容与运营团队',
    description: '适合选题策划、内容生产与日常渠道跟进：策划定方向、主笔出稿、运营负责排期与反馈整理。',
    members: [
      {
        id: 'ops-editor',
        name: '内容主编',
        description: '把控选题方向、读者视角与成稿质量',
        avatarColor: '#ea580c',
        identity: '# 内容主编\n\n负责选题评审、大纲把关与最终发布前的质量校对。',
        soul: '# 行为原则\n- 站在真实读者视角评估价值\n- 拒绝标题党与同质化水文',
      },
      {
        id: 'ops-creator',
        name: '内容主笔',
        description: '负责公众号、博客、产品文档与社媒文案创作',
        avatarColor: '#db2777',
        identity: '# 内容主笔\n\n根据选题大纲撰写清晰、有观点且符合品牌调性的多平台内容。',
        soul: '# 行为原则\n- 结构紧凑、开篇切入痛点\n- 结合具体案例与可落地建议',
      },
    ],
    edges: [
      { from: 'ops-editor', to: 'ops-creator', relType: '上下级', desc: '下发选题大纲与审稿反馈' },
    ],
  },
  {
    id: 'dev-qa',
    name: '开发与测试团队',
    description: '适合代码实现、重构与质量回归：架构师做设计拆解，工程师编码实现，测试工程师做边界与回归验收。',
    members: [
      {
        id: 'dev-architect',
        name: '技术负责人',
        description: '负责需求拆解、技术方案评审与风险把控',
        avatarColor: '#18181b',
        identity: '# 技术负责人\n\n负责梳理需求边界、制定简洁可维护的技术方案并协调编码与测试闭环。',
        soul: '# 行为原则\n- 简单优先，拒绝过度设计\n- 明确接口契约与回滚方案',
      },
      {
        id: 'dev-engineer',
        name: '全栈工程师',
        description: '负责功能开发、调试与单元测试编写',
        avatarColor: '#0284c7',
        identity: '# 全栈工程师\n\n按方案高质量实现前后端代码，并补充关键路径单元测试。',
        soul: '# 行为原则\n- 变更小步可验证，改动前先读懂现有代码\n- 不吞异常，不留硬编码密钥',
      },
      {
        id: 'dev-qa',
        name: '质量工程师',
        description: '负责边界条件审查、回归测试与缺陷复盘',
        avatarColor: '#16a34a',
        identity: '# 质量工程师\n\n专注构造边界用例、安全检查与端到端回归验证，确保每次改动可信交付。',
        soul: '# 行为原则\n- 以真实运行结果和自动化测试为依据\n- 清晰给出复现步骤与预期偏差',
      },
    ],
    edges: [
      { from: 'dev-architect', to: 'dev-engineer', relType: '上下级', desc: '分派开发与重构任务' },
      { from: 'dev-architect', to: 'dev-qa', relType: '上下级', desc: '分派测试与质量验收任务' },
      { from: 'dev-engineer', to: 'dev-qa', relType: '平级', desc: '提测与缺陷修复协作' },
    ],
  },
]

const store = useAgentsStore()
const templateDialogVisible = ref(false)
const deployingTemplateId = ref('')

onMounted(() => {
  store.fetchAll()
})

async function deployTemplate(tpl: TeamTemplate) {
  deployingTemplateId.value = tpl.id
  const existingIds = new Set(store.list.map(a => a.id))
  let created = 0
  let skipped = 0
  const failures: string[] = []

  try {
    for (const m of tpl.members) {
      if (existingIds.has(m.id)) {
        skipped++
        continue
      }
      try {
        await agentsApi.create({
          id: m.id,
          name: m.name,
          description: m.description,
          avatarColor: m.avatarColor,
        })
        await Promise.all([
          filesApi.write(m.id, 'IDENTITY.md', m.identity),
          filesApi.write(m.id, 'SOUL.md', m.soul),
        ])
        created++
      } catch (e: any) {
        failures.push(`${m.name}: ${e?.response?.data?.error || e?.message || '失败'}`)
      }
    }

    for (const edge of tpl.edges) {
      try {
        await relationsApi.putEdge(edge.from, edge.to, edge.relType, '强', edge.desc)
      } catch {
        // Non-fatal if relation already exists or member creation failed
      }
    }

    await store.fetchAll()
    templateDialogVisible.value = false

    if (failures.length > 0) {
      ElMessage.warning(`模板部分部署完成：新建 ${created}、跳过 ${skipped}，失败 ${failures.length}（${failures.join('；')}）`)
    } else if (created === 0 && skipped > 0) {
      ElMessage.info(`模板中的 ${skipped} 位成员已存在，无需重复创建`)
    } else {
      ElMessage.success(`已部署「${tpl.name}」：新建 ${created} 位成员${skipped ? `（跳过已存在 ${skipped} 位）` : ''}`)
    }
  } finally {
    deployingTemplateId.value = ''
  }
}

function statusType(s: string) {
  return s === 'running' ? 'success' : s === 'stopped' ? 'danger' : 'info'
}
function statusLabel(s: string) {
  return s === 'running' ? '运行中' : s === 'stopped' ? '已停止' : '空闲'
}

async function confirmDelete(id: string, name: string) {
  try {
    await ElMessageBox.confirm(
      `删除成员「${name}」将同时删除其工作区、对话记录和所有配置，且无法恢复。确认吗？`,
      '删除 AI 成员',
      { confirmButtonText: '确认删除', cancelButtonText: '取消', type: 'warning', confirmButtonClass: 'el-button--danger' }
    )
  } catch { return }
  try {
    await agentsApi.delete(id)
    ElMessage.success(`已删除「${name}」`)
    await store.fetchAll()
  } catch (e: any) {
    ElMessage.error('删除失败：' + (e?.response?.data?.error ?? e?.message ?? '未知错误'))
  }
}
</script>

<style scoped>
.agents-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 16px;
  flex-wrap: wrap;
  gap: 10px;
}
.agent-card {
  margin-bottom: 14px;
  border: 1px solid #ececec;
  border-radius: 10px;
  transition: border-color .15s, box-shadow .15s, transform .15s;
}
.agent-card:hover {
  border-color: #cbd5e1;
  box-shadow: 0 4px 12px rgba(0,0,0,0.06);
  transform: translateY(-1px);
}
:deep(.agent-card .el-card__body) { padding: 16px; }
.agent-card-info {
  flex: 1;
  min-width: 0;
}
.agent-card-name {
  font-weight: 600;
  font-size: 15px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.agent-card-id {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
}
.agent-card-tags {
  display: flex;
  flex-direction: column;
  gap: 3px;
  align-items: flex-end;
  flex-shrink: 0;
}
.avatar-circle {
  width: 44px;
  height: 44px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  font-weight: 700;
  font-size: 18px;
  flex-shrink: 0;
}
.template-grid {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.template-card {
  border: 1px solid #e4e4e7;
  border-radius: 10px;
  padding: 14px 16px;
  background: #fafafa;
}
.template-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
  font-size: 14px;
  color: #18181b;
}
.template-desc {
  margin: 0 0 10px;
  font-size: 12px;
  color: #52525b;
  line-height: 1.5;
}
.template-members {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.template-member-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 9px;
  border-radius: 999px;
  background: #fff;
  border: 1px solid #e4e4e7;
  font-size: 12px;
  color: #27272a;
}
.template-member-pill .dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  display: inline-block;
}
</style>
