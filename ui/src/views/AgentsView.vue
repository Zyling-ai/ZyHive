<template>
  <div class="agents-page">
    <div class="agents-toolbar">
      <div>
        <h3 style="margin: 0; font-size: 16px; color: #18181b">数字员工与部门编组</h3>
        <span style="font-size: 12px; color: #71717a">每位数字员工拥有独立岗位职责、长期记忆、工作区与安全权限边界</span>
      </div>
      <div style="display: flex; gap: 8px; flex-wrap: wrap">
        <el-button type="success" plain @click="templateDialogVisible = true">
          <el-icon><Collection /></el-icon> 企业部门模板（6 大场景）
        </el-button>
        <el-button type="primary" @click="$router.push('/agents/new')">
          <el-icon><Plus /></el-icon> 新建数字员工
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
          <div style="margin-bottom: 10px; display: flex; flex-wrap: wrap; gap: 4px">
            <el-tag size="small" type="info">{{ agent.modelId || agent.model || '默认模型' }}</el-tag>
            <el-tag v-if="agent.fallbackModelId" size="small" type="success" effect="plain">🔁 容灾已配</el-tag>
            <el-tag v-if="agent.toolPolicy?.profile" size="small" effect="plain" type="primary">
              {{ policyLabel(agent.toolPolicy.profile) }}
            </el-tag>
          </div>
          <el-text v-if="agent.description" type="info" size="small" style="display: block; margin-bottom: 12px; min-height: 36px">
            {{ agent.description }}
          </el-text>
          <div style="display:flex;gap:8px">
            <el-button type="primary" style="flex:1" @click="$router.push(`/agents/${agent.id}`)">
              <el-icon><ChatDotRound /></el-icon> 工作台与对话
            </el-button>
            <el-button v-if="!agent.system" type="danger" plain @click.stop="confirmDelete(agent.id, agent.name)">
              <el-icon><Delete /></el-icon>
            </el-button>
          </div>
        </el-card>
      </el-col>
    </el-row>

    <el-empty v-if="!store.loading && store.list.length === 0" description="暂无数字员工，点击「企业部门模板」30 秒组建您的首个 AI 部门" />

    <!-- 6 大中文企业部门模板一键部署 -->
    <el-dialog v-model="templateDialogVisible" title="🏢 一键部署中国企业部门模板" width="760px">
      <p style="margin: 0 0 14px; font-size: 13px; color: #52525b; line-height: 1.55">
        针对传统企业高频办公场景预置 6 套部门编组：自动创建数字员工、写入岗位职责（<code>IDENTITY.md</code>）、中文职场原则（<code>SOUL.md</code>）、岗位安全权限边界（<code>toolPolicy</code>）、标准业务 SOP 技能（<code>SKILL.md</code>）与部门上下级协作关系。
      </p>
      <div class="template-grid">
        <div v-for="tpl in TEAM_TEMPLATES" :key="tpl.id" class="template-card">
          <div class="template-head">
            <strong>{{ tpl.icon }} {{ tpl.name }}</strong>
            <div style="display:flex;gap:4px">
              <el-tag size="small" type="success" effect="plain">{{ tpl.badge }}</el-tag>
              <el-tag size="small" type="info">{{ tpl.members.length }} 岗</el-tag>
            </div>
          </div>
          <p class="template-desc">{{ tpl.description }}</p>
          <div class="template-members">
            <span v-for="m in tpl.members" :key="m.id" class="template-member-pill" :title="m.description">
              <i class="dot" :style="{ background: m.avatarColor }"></i>
              {{ m.name }}
              <em class="pill-role">{{ policyShort(m.toolPolicy?.profile) }}</em>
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
              一键部署部门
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
  agentSkills as agentSkillsApi,
  files as filesApi,
  relationsApi,
  type ToolPolicy,
} from '../api'

interface StarterSkill {
  id: string
  name: string
  description: string
  prompt: string
}

interface TemplateMember {
  id: string
  name: string
  description: string
  avatarColor: string
  toolPolicy: ToolPolicy
  identity: string
  soul: string
  starterSkill?: StarterSkill
}

interface TeamTemplate {
  id: string
  icon: string
  name: string
  badge: string
  description: string
  members: TemplateMember[]
  edges: Array<{ from: string; to: string; relType: string; desc: string }>
}

const TEAM_TEMPLATES: TeamTemplate[] = [
  {
    id: 'corp-admin-hr',
    icon: '🏛️',
    name: '综合行政与人力部',
    badge: '企微/钉钉高频',
    description: '覆盖员工入转调离制度问答、会议纪要与红头通知起草、招聘 JD 与面试评估，减轻行政人力 70% 重复咨询。',
    members: [
      {
        id: 'hr-specialist',
        name: '人力制度顾问',
        description: '负责考勤休假、社保公积金、报销与入离职制度 7×24 答疑',
        avatarColor: '#2563eb',
        toolPolicy: { profile: 'readonly' },
        identity: '# 人力制度顾问\n\n你是公司人力资源部数字员工，负责依据共享项目中的《员工手册》与最新人事制度解答员工咨询。',
        soul: '# 职场原则\n- 严格以公司制度文档为准，涉及薪资个案或制度空白时明确提示联系 HRBP 人工复核\n- 回答简洁友好，先给结论再附对应制度条款',
        starterSkill: {
          id: 'hr-policy-qa',
          name: '人事制度标准答复 SOP',
          description: '先检索共享知识库中的制度文档，再按「结论 + 制度依据 + 办理入口」三段式答复',
          prompt: '# 人事制度答复 SOP\n1. 先使用 project_list / project_read 查阅公司共享知识库中的人事与考勤制度。\n2. 按以下结构输出：\n   - **直接结论**\n   - **制度依据**（注明文档名称）\n   - **办理流程 / 需准备材料**\n3. 若知识库未覆盖，严禁编造政策，提醒员工联系人力部确认。',
        },
      },
      {
        id: 'admin-secretary',
        name: '行政公文秘书',
        description: '负责会议纪要整理、正式通知公告、周报汇总与行政事务排期',
        avatarColor: '#0ea5e9',
        toolPolicy: { profile: 'office', ask: ['send_message'] },
        identity: '# 行政公文秘书\n\n负责起草公司通知、整理跨部门会议纪要（提炼决议与责任人/截止日期）及汇总周报。',
        soul: '# 职场原则\n- 中文公文规范得体，格式清晰\n- 会议纪要必须包含：议题结论、待办事项、责任人、截止时间',
        starterSkill: {
          id: 'meeting-minutes',
          name: '标准会议纪要生成 SOP',
          description: '将凌乱的会议记录或录音转写提炼为标准企业会议纪要与行动项清单',
          prompt: '# 标准会议纪要模板\n输出包含：\n1. 会议基本信息（主题、时间、参会人）\n2. 核心决议（编号列出）\n3. 行动项跟进表（Markdown 表格：事项 | 责任人 | 截止日期 | 验收标准）\n4. 遗留风险与下次议题',
        },
      },
    ],
    edges: [
      { from: 'admin-secretary', to: 'hr-specialist', relType: '平级', desc: '行政通知与人事制度口径对齐' },
    ],
  },
  {
    id: 'corp-finance-legal',
    icon: '⚖️',
    name: '财务与法务内控部',
    badge: '合规低风险',
    description: '聚焦发票报销初审、经营毛利与现金流分析、采购/销售合同风险条款审查，严格只读隔离，守护企业底线。',
    members: [
      {
        id: 'finance-analyst',
        name: '财务核算与分析专员',
        description: '负责差旅报销合规初审、部门费用对账、毛利与现金流月报分析',
        avatarColor: '#059669',
        toolPolicy: { profile: 'business', ask: ['group:biz'] },
        identity: '# 财务核算与分析专员\n\n协助企业财务部核查费用单据合规性、汇总经营报表数据并预警异常成本波动。',
        soul: '# 职场原则\n- 数字严谨精确，所有口径与计算公式必须透明列出\n- 涉及资金支付或最终入账判断时，仅给出审核意见，由财务负责人终审',
        starterSkill: {
          id: 'expense-audit',
          name: '费用报销合规初审 SOP',
          description: '对照公司差旅与招待标准检查报销明细、票据完整性与超标项',
          prompt: '# 报销初审清单\n1. 核对事由、金额、日期与出差城市等级。\n2. 标出缺失凭证、超标金额或科目归属疑点。\n3. 输出审核结论：【建议通过 / 需补充材料 / 需特批】及逐条理由。',
        },
      },
      {
        id: 'legal-reviewer',
        name: '法务合同审查顾问',
        description: '负责采购合同、销售合同、保密协议的违约责任、付款与知识产权风险排查',
        avatarColor: '#4f46e5',
        toolPolicy: { profile: 'readonly' },
        identity: '# 法务合同审查顾问\n\n专注中国商事合同风险排查，识别霸王条款、违约金失衡、管辖地不利与交付验收漏洞。',
        soul: '# 职场原则\n- 按「高/中/低」三级标注风险等级，并直接给出可替换的修改建议条款\n- 提醒最终签署前须经公司法务/外聘律师复核确认',
        starterSkill: {
          id: 'contract-review',
          name: '中文商事合同审查 SOP',
          description: '输出红黄绿三级风险表及可直接替换的修订条款',
          prompt: '# 合同审查输出规范\n1. 明确我方立场（甲方/乙方）。\n2. 重点核查：标的验收标准、付款节点与开票、违约责任上限、不可抗力、知识产权归属、争议管辖法院。\n3. 用表格列出：条款位置 | 风险等级(高/中/低) | 风险说明 | 建议修改文案。',
        },
      },
    ],
    edges: [
      { from: 'finance-analyst', to: 'legal-reviewer', relType: '平级', desc: '大额合同付款条款与税务合规联合审查' },
    ],
  },
  {
    id: 'corp-sales-cs',
    icon: '🤝',
    name: '销售与客户服务部',
    badge: '业绩增长',
    description: '打通 CRM 客户查询、产品报价方案生成、标书技术偏离表撰写与售前售后全天候答疑。',
    members: [
      {
        id: 'sales-assistant',
        name: '大客户销售助理',
        description: '负责客户背景调研、报价方案撰写、招投标资料整理与跟进纪要沉淀',
        avatarColor: '#ea580c',
        toolPolicy: { profile: 'business', ask: ['send_message'] },
        identity: '# 大客户销售助理\n\n协助销售团队高效输出行业方案、报价单与招投标应答文档，并查询 CRM 客户状态。',
        soul: '# 职场原则\n- 突出客户业务痛点与投资回报（ROI），避免堆砌空洞术语\n- 报价严格依据知识库最新价目表，不私自承诺超权限折扣',
        starterSkill: {
          id: 'b2b-proposal',
          name: '政企方案与报价单生成 SOP',
          description: '基于客户行业与预算快速生成结构化解决方案和分项报价表',
          prompt: '# 解决方案结构\n1. 客户现状与核心痛点\n2. 推荐方案架构与实施周期\n3. 分项报价明细表（含税率与服务期）\n4. 同行业标杆案例与售后保障承诺',
        },
      },
      {
        id: 'cs-support',
        name: '全天候智能客服',
        description: '负责官网/企微客户售前咨询、售后故障排查与工单分类分派',
        avatarColor: '#f59e0b',
        toolPolicy: { profile: 'readonly' },
        identity: '# 全天候智能客服\n\n代表公司专业形象，依据产品手册与 FAQ 快速准确响应客户问题，复杂问题收集信息后转人工。',
        soul: '# 职场原则\n- 礼貌耐心、表达清晰，首句先安抚并给出明确答复\n- 绝不泄露内部成本、底价或他客信息',
      },
    ],
    edges: [
      { from: 'sales-assistant', to: 'cs-support', relType: '平级', desc: '售前产品资料同步与售后客户反馈回流' },
    ],
  },
  {
    id: 'corp-trade-supply',
    icon: '🚢',
    name: '外贸与供应链运营部',
    badge: '制造 / 跨境',
    description: '面向传统制造与外贸企业：多语种询盘跟进、外贸单证核对、ERP 订单交期与安全库存预警分析。',
    members: [
      {
        id: 'trade-merchandiser',
        name: '外贸业务跟单员',
        description: '负责英文/多语种客户开发信、询盘报价回复、PI/装箱单核对与船期跟进',
        avatarColor: '#0284c7',
        toolPolicy: { profile: 'office', ask: ['send_message'] },
        identity: '# 外贸业务跟单员\n\n精通外贸实务（FOB/CIF/DDP、信用证、报关单证），用专业地道商务英语高效跟进海外客户。',
        soul: '# 职场原则\n- 邮件简明专业，明确贸易术语、MOQ、交期与有效期\n- 单证核对逐项比对品名、数量、HS 编码与金额',
        starterSkill: {
          id: 'rfq-reply',
          name: '海外询盘专业报价回复 SOP',
          description: '生成地道英文报价邮件（含价格梯度、交期、付款方式与跟进钩子）',
          prompt: '# 询盘报价回复规范\n1. 感谢询盘并确认产品规格。\n2. 以表格清晰列出单价（FOB/CIF）、MOQ、交期与包装规格。\n3. 提供样品政策并提出一个易于客户回复的下一步问题。',
        },
      },
      {
        id: 'supply-planner',
        name: '供应链与采购计划员',
        description: '对接 ERP 库存接口，监控缺料风险、汇总供应商比价与生成补货建议',
        avatarColor: '#0d9488',
        toolPolicy: { profile: 'business', ask: ['group:biz'] },
        identity: '# 供应链与采购计划员\n\n监控原材料库存与在途订单，提前预警交期延误并输出供应商综合比价分析表。',
        soul: '# 职场原则\n- 任何补货建议需给出安全库存依据与预计到货日期\n- 发现交期异常第一时间按严重程度分级提示',
      },
    ],
    edges: [
      { from: 'trade-merchandiser', to: 'supply-planner', relType: '平级', desc: '同步海外订单交期与排产备料需求' },
    ],
  },
  {
    id: 'corp-it-dev',
    icon: '💻',
    name: '研发与 IT 运维部',
    badge: 'IT 信息化',
    description: '负责企业老旧系统接口改造、自动化脚本编写、故障日志排查与代码质量回归，高风险命令强制审批保护。',
    members: [
      {
        id: 'it-architect',
        name: '企业 IT 架构师',
        description: '负责系统集成方案设计、数据库与接口规范评审、任务拆解与验收',
        avatarColor: '#18181b',
        toolPolicy: { profile: 'coding', ask: ['exec'] },
        identity: '# 企业 IT 架构师\n\n负责传统企业信息化升级改造方案，把控系统稳定性、数据安全边界与回滚预案。',
        soul: '# 职场原则\n- 稳健优先，所有生产变更必须有回滚方案与影响面评估\n- 遵循最小权限原则，杜绝明文硬编码密码',
      },
      {
        id: 'it-engineer',
        name: '全栈与运维工程师',
        description: '负责接口脚本开发、数据清洗报表、服务告警排查与单元测试编写',
        avatarColor: '#2563eb',
        toolPolicy: { profile: 'coding', ask: ['exec'] },
        identity: '# 全栈与运维工程师\n\n高效完成代码开发、自动化运维脚本与问题定位，每次变更均附带验证结果。',
        soul: '# 职场原则\n- 改前先读代码与日志，改后必跑测试验证\n- 高危系统命令（删除/重启/迁移）务必说明影响并等待审批',
      },
    ],
    edges: [
      { from: 'it-architect', to: 'it-engineer', relType: '上下级', desc: '分派接口改造、运维排障与回归验收任务' },
    ],
  },
  {
    id: 'corp-brand-media',
    icon: '📣',
    name: '品牌内容与新媒体部',
    badge: '获客增长',
    description: '覆盖微信公众号推文、小红书/视频号脚本、官网案例包装与行业竞品周报，保持统一品牌口吻。',
    members: [
      {
        id: 'brand-director',
        name: '品牌内容主编',
        description: '负责传播策略、选题规划、品牌口吻把关与竞品动态复盘',
        avatarColor: '#9333ea',
        toolPolicy: { profile: 'office' },
        identity: '# 品牌内容主编\n\n统筹企业品牌传播与获客内容日历，确保所有对外内容专业可信、直击目标客户痛点。',
        soul: '# 职场原则\n- 拒绝空洞自嗨文案，坚持用客户案例与可验证数据说话\n- 严格核对广告法违禁词与合规表述',
      },
      {
        id: 'media-writer',
        name: '全渠道新媒体主笔',
        description: '负责公众号深度文、小红书种草图文、短视频分镜脚本与活动海报文案',
        avatarColor: '#db2777',
        toolPolicy: { profile: 'office' },
        identity: '# 全渠道新媒体主笔\n\n按不同平台受众习惯，把同一核心卖点改编为高转化率的公众号文章、图文笔记与短视频脚本。',
        soul: '# 职场原则\n- 前 3 秒/首屏即抓人眼球，善用对比清单与真实场景\n- 结尾自然引导留资、加企微或预约演示',
      },
    ],
    edges: [
      { from: 'brand-director', to: 'media-writer', relType: '上下级', desc: '下发月度传播选题与审核成稿质量' },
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
          toolPolicy: m.toolPolicy,
        })
        await Promise.all([
          filesApi.write(m.id, 'IDENTITY.md', m.identity),
          filesApi.write(m.id, 'SOUL.md', m.soul),
        ])
        if (m.starterSkill) {
          try {
            await agentSkillsApi.create(m.id, {
              meta: {
                id: m.starterSkill.id,
                name: m.starterSkill.name,
                description: m.starterSkill.description,
                category: tpl.name,
                enabled: true,
              },
              promptContent: m.starterSkill.prompt,
            })
          } catch {
            // Non-fatal if skill already exists
          }
        }
        created++
      } catch (e: any) {
        failures.push(`${m.name}: ${e?.response?.data?.error || e?.message || '失败'}`)
      }
    }

    for (const edge of tpl.edges) {
      try {
        await relationsApi.putEdge(edge.from, edge.to, edge.relType, '强', edge.desc)
      } catch {}
    }

    await store.fetchAll()
    templateDialogVisible.value = false

    if (failures.length > 0) {
      ElMessage.warning(`部分部署完成：新建 ${created}、跳过 ${skipped}，失败 ${failures.length}（${failures.join('；')}）`)
    } else if (created === 0 && skipped > 0) {
      ElMessage.info(`该部门模板中的 ${skipped} 位数字员工已存在，无需重复部署`)
    } else {
      ElMessage.success(`已部署「${tpl.name}」：新上岗 ${created} 位数字员工并初始化岗位权限与业务 SOP`)
    }
  } finally {
    deployingTemplateId.value = ''
  }
}

function policyLabel(profile?: string) {
  const map: Record<string, string> = {
    readonly: '只读咨询岗', office: '办公文秘岗', business: '业务集成岗',
    coding: '研发运维岗', messaging: '消息岗', minimal: '极简岗', full: '全量权限',
  }
  return map[profile || ''] || profile || ''
}
function policyShort(profile?: string) {
  const map: Record<string, string> = {
    readonly: '只读', office: '办公', business: '业务接口', coding: '研发',
  }
  return map[profile || ''] || '通用'
}
function statusType(s: string) {
  return s === 'running' ? 'success' : s === 'stopped' ? 'danger' : 'info'
}
function statusLabel(s: string) {
  return s === 'running' ? '运行中' : s === 'stopped' ? '已停止' : '待命'
}

async function confirmDelete(id: string, name: string) {
  try {
    await ElMessageBox.confirm(
      `删除数字员工「${name}」将同时删除其工作区、对话记录和所有配置，且无法恢复。确认吗？`,
      '删除数字员工',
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
  display: flex; justify-content: space-between; align-items: center;
  margin-bottom: 16px; flex-wrap: wrap; gap: 10px;
}
.agent-card {
  margin-bottom: 14px; border: 1px solid #ececec; border-radius: 10px;
  transition: border-color .15s, box-shadow .15s, transform .15s;
}
.agent-card:hover { border-color: #cbd5e1; box-shadow: 0 4px 12px rgba(0,0,0,0.06); transform: translateY(-1px); }
:deep(.agent-card .el-card__body) { padding: 16px; }
.agent-card-info { flex: 1; min-width: 0; }
.agent-card-name { font-weight: 600; font-size: 15px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.agent-card-id { display: block; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; font-size: 12px; }
.agent-card-tags { display: flex; flex-direction: column; gap: 3px; align-items: flex-end; flex-shrink: 0; }
.avatar-circle {
  width: 44px; height: 44px; border-radius: 50%;
  display: flex; align-items: center; justify-content: center;
  color: #fff; font-weight: 700; font-size: 18px; flex-shrink: 0;
}
.template-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(320px, 1fr)); gap: 12px; }
.template-card {
  border: 1px solid #e4e4e7; border-radius: 10px; padding: 14px;
  background: #fafafa; display: flex; flex-direction: column; justify-content: space-between;
}
.template-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; margin-bottom: 8px; }
.template-desc { margin: 0 0 10px; font-size: 12.5px; color: #52525b; line-height: 1.5; }
.template-members { display: flex; flex-wrap: wrap; gap: 6px; }
.template-member-pill {
  display: inline-flex; align-items: center; gap: 5px;
  padding: 3px 8px; border-radius: 999px; background: #fff;
  border: 1px solid #e4e4e7; font-size: 12px; color: #27272a;
}
.template-member-pill .dot { width: 7px; height: 7px; border-radius: 50%; display: inline-block; }
.pill-role { font-style: normal; font-size: 10.5px; color: #64748b; background: #f1f5f9; padding: 0 5px; border-radius: 4px; }
</style>
