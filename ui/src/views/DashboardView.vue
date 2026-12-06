<template>
  <div class="dashboard-page">
    <div class="dash-head">
      <div>
        <h2 class="dash-title">企业数字员工运营总览</h2>
        <p class="dash-sub">实时掌握在岗数字员工、运行可靠性、估算费用与企业系统接入进度</p>
      </div>
      <div class="dash-actions">
        <el-radio-group :model-value="currency" size="small" @update:model-value="(v: any) => setCurrency(v)">
          <el-radio-button value="CNY">¥ 人民币</el-radio-button>
          <el-radio-button value="USD">$ 美元</el-radio-button>
        </el-radio-group>
        <el-button size="small" @click="loadAll" :loading="loading">刷新</el-button>
      </div>
    </div>

    <!-- ── 紧急待审批高风险操作提示横幅 ── -->
    <div v-if="pendingApprovals.length > 0" class="approval-alert-card">
      <div class="aa-head">
        <span class="aa-title">🛡️ 有 {{ pendingApprovals.length }} 项高风险操作等待管理员审批</span>
        <el-tag size="small" type="warning">执行暂停中，超时将自动拒绝</el-tag>
      </div>
      <div class="aa-list">
        <div v-for="req in pendingApprovals" :key="req.id" class="aa-row">
          <div class="aa-info">
            <el-tag size="small" effect="plain">{{ req.agentId }}</el-tag>
            <code class="aa-tool">{{ req.toolName }}</code>
            <span class="aa-preview">{{ previewApproval(req.input) }}</span>
          </div>
          <div class="aa-btns">
            <el-button size="small" type="danger" plain @click="decideApproval(req.id, false)">拒绝</el-button>
            <el-button size="small" type="success" @click="decideApproval(req.id, true)">允许执行</el-button>
          </div>
        </div>
      </div>
    </div>

    <!-- 默认模型连接失败 / 未配置模型警告 -->
    <div v-if="!modelsLoading && defaultModelFailed" class="no-model-banner warn-model-banner">
      <div class="no-model-banner-left">
        <span class="no-model-banner-icon">🚫</span>
        <div>
          <div class="no-model-banner-title">默认模型「{{ defaultModelName }}」连接失败</div>
          <div class="no-model-banner-desc">请检查 API Key 或网络连通性；国内企业建议优先配置 DeepSeek、通义千问、火山方舟（豆包）或内网 Ollama。</div>
        </div>
      </div>
      <router-link to="/settings?tab=models" class="no-model-banner-btn">去配置 →</router-link>
    </div>

    <!-- ── 4 步企业上线清单（实时自动检测进度）── -->
    <el-card shadow="never" class="onboard-card" v-if="!onboardingDismissed || completedSteps < 4">
      <div class="ob-header">
        <div class="ob-title-group">
          <span class="ob-title">🚀 传统企业 AI 升级接入清单</span>
          <el-tag size="small" :type="completedSteps === 4 ? 'success' : 'primary'">
            已完成 {{ completedSteps }} / 4 步
          </el-tag>
        </div>
        <el-button v-if="completedSteps === 4" size="small" text @click="dismissOnboarding">收起清单</el-button>
      </div>
      <div class="ob-steps">
        <div v-for="(step, idx) in onboardingSteps" :key="step.key" class="ob-step" :class="{ done: step.done }">
          <div class="ob-step-top">
            <span class="ob-num">{{ step.done ? '✓' : idx + 1 }}</span>
            <strong class="ob-step-title">{{ step.title }}</strong>
          </div>
          <div class="ob-step-desc">{{ step.desc }}</div>
          <div class="ob-step-foot">
            <span class="ob-status">{{ step.done ? step.doneLabel : step.todoLabel }}</span>
            <router-link :to="step.to" class="ob-link">{{ step.done ? '管理 →' : step.cta }}</router-link>
          </div>
        </div>
      </div>
    </el-card>

    <!-- ── 管理层核心 KPI 卡片 ── -->
    <el-row :gutter="12" style="margin-bottom: 18px">
      <el-col :xs="12" :sm="12" :md="6">
        <el-card shadow="never" class="stat-card stat-card--members">
          <div class="stat-label">在岗数字员工</div>
          <div class="stat-value">{{ nonSystemAgents.length }}</div>
          <div class="stat-sub">累计对话 {{ stats?.sessions.total ?? 0 }} 次</div>
        </el-card>
      </el-col>
      <el-col :xs="12" :sm="12" :md="6">
        <el-card shadow="never" class="stat-card stat-card--sessions">
          <div class="stat-label">运行成功率 / 缓存命中</div>
          <div class="stat-value">{{ runSuccessText }}</div>
          <div class="stat-sub">Prompt 缓存命中 {{ (runStats.cacheHitRate * 100).toFixed(0) }}%</div>
        </el-card>
      </el-col>
      <el-col :xs="12" :sm="12" :md="6">
        <el-card shadow="never" class="stat-card stat-card--messages">
          <div class="stat-label">估算累计费用（{{ currency }}）</div>
          <div class="stat-value">{{ formatEstimatedCost(runStats.totalCostUsd, 2) }}</div>
          <div class="stat-sub">Token 总量 {{ formatTokens(stats?.sessions.totalTokens ?? 0) }}</div>
        </el-card>
      </el-col>
      <el-col :xs="12" :sm="12" :md="6">
        <el-card shadow="never" class="stat-card stat-card--tokens">
          <div class="stat-label">已接入办公渠道 &amp; 业务接口</div>
          <div class="stat-value">{{ channelTotal }} / {{ connectorCount }}</div>
          <div class="stat-sub">企微 {{ channelCounts.wecom || 0 }} · 钉钉 {{ channelCounts.dingtalk || 0 }} · 飞书 {{ channelCounts.feishu || 0 }}</div>
        </el-card>
      </el-col>
    </el-row>

    <!-- ── 成员活跃排行 ── -->
    <el-card shadow="never" style="margin-bottom: 18px" v-if="stats?.topAgents?.length">
      <template #header>
        <div class="card-head-row">
          <span style="font-weight: 600">📊 部门与成员用量排行</span>
          <router-link to="/settings?tab=usage" class="head-more">查看完整账单 →</router-link>
        </div>
      </template>
      <el-table :data="stats!.topAgents" stripe size="small" style="width: 100%">
        <el-table-column label="数字员工" min-width="150">
          <template #default="{ row }">
            <el-button type="primary" link @click="$router.push(`/agents/${row.id}`)">{{ row.name }}</el-button>
          </template>
        </el-table-column>
        <el-table-column label="会话数" width="100" align="center">
          <template #default="{ row }"><el-tag size="small" type="info">{{ row.sessions }}</el-tag></template>
        </el-table-column>
        <el-table-column label="消息数" width="100" align="center">
          <template #default="{ row }">{{ row.messages }}</template>
        </el-table-column>
        <el-table-column label="Token 用量" width="140" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="row.tokens > 100000 ? 'danger' : row.tokens > 50000 ? 'warning' : 'success'" effect="plain">
              {{ formatTokens(row.tokens) }}
            </el-tag>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <!-- ── 全员在岗状态 ── -->
    <el-card shadow="never">
      <template #header>
        <div class="card-head-row">
          <span style="font-weight: 600">👥 数字员工在岗状态</span>
          <div style="display:flex;gap:8px">
            <el-button size="small" @click="$router.push('/automation?tab=enterprise')">企业系统接入</el-button>
            <el-button type="primary" size="small" @click="$router.push('/team?tab=members')">管理团队</el-button>
          </div>
        </div>
      </template>
      <el-table :data="nonSystemAgents" stripe size="small" style="width: 100%">
        <el-table-column label="员工" min-width="160">
          <template #default="{ row }">
            <div style="display: flex; align-items: center; gap: 8px;">
              <div class="avatar-dot" :style="{ background: row.avatarColor || '#2563eb' }">
                {{ row.name.charAt(0) }}
              </div>
              <div>
                <div style="font-weight:600;color:#0f172a">{{ row.name }}</div>
                <div v-if="row.description" style="font-size:11.5px;color:#64748b;max-width:220px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">
                  {{ row.description }}
                </div>
              </div>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="主用 / 容灾模型" min-width="200">
          <template #default="{ row }">
            <el-tag size="small" type="info">{{ row.modelId || row.model || '默认模型' }}</el-tag>
            <el-tag v-if="row.fallbackModelId" size="small" type="success" effect="plain" style="margin-left:4px" title="主模型故障时自动切换">
              🔁 {{ row.fallbackModelId }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="权限角色" width="120">
          <template #default="{ row }">
            <el-tag size="small" effect="plain" :type="policyTagType(row.toolPolicy?.profile)">
              {{ policyLabel(row.toolPolicy?.profile) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="90">
          <template #default="{ row }">
            <el-tag :type="statusType(row.status)" size="small">{{ statusLabel(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="90">
          <template #default="{ row }">
            <el-button type="primary" size="small" link @click="$router.push(`/agents/${row.id}`)">进入工作台</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-if="nonSystemAgents.length === 0" description="暂未组建数字员工，点击右上角「管理团队」一键部署中国企业部门模板" />
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import { useAgentsStore } from '../stores/agents'
import {
  statsApi,
  models as modelsApi,
  projects as projectsApi,
  runsApi,
  connectorsApi,
  channelsOverviewApi,
  type StatsResult,
  type RunSummaryStats,
} from '../api'
import { useCurrencyDisplay } from '../composables/useCurrencyDisplay'
import { useApprovals, approve as approveReq, deny as denyReq } from '../composables/useApprovals'

const agentStore = useAgentsStore()
const { currency, setCurrency, formatEstimatedCost } = useCurrencyDisplay()
const approvals = useApprovals()
const pendingApprovals = computed(() => approvals.pending.value || [])

const loading = ref(false)
const stats = ref<StatsResult | null>(null)
const modelCount = ref<number>(-1)
const modelsLoading = ref(true)
const defaultModelFailed = ref(false)
const defaultModelName = ref('')
const projectCount = ref(0)
const connectorCount = ref(0)
const channelTotal = ref(0)
const channelCounts = ref<Record<string, number>>({})
const runStats = ref<RunSummaryStats>({
  totalRuns: 0, succeeded: 0, failed: 0, interrupted: 0, running: 0,
  totalCostUsd: 0, totalInputTokens: 0, totalOutputTokens: 0,
  totalCacheReadTokens: 0, cacheHitRate: 0, avgDurationMs: 0,
})

const onboardingDismissed = ref(localStorage.getItem('zyhive_onboard_dismissed') === '1')
function dismissOnboarding() {
  onboardingDismissed.value = true
  localStorage.setItem('zyhive_onboard_dismissed', '1')
}

const nonSystemAgents = computed(() => agentStore.list.filter(a => !a.system))

const runSuccessText = computed(() => {
  if (!runStats.value.totalRuns) return '—'
  return `${((runStats.value.succeeded / runStats.value.totalRuns) * 100).toFixed(0)}%`
})

const onboardingSteps = computed(() => [
  {
    key: 'model',
    title: '① 接入大模型',
    desc: '配置 DeepSeek / 通义千问 / 豆包 / 内网 Ollama 或 Claude 等模型凭证',
    done: modelCount.value > 0 && !defaultModelFailed.value,
    doneLabel: `已接入 ${Math.max(0, modelCount.value)} 个模型`,
    todoLabel: '待配置模型 Key',
    to: '/settings?tab=models',
    cta: '去配置模型 →',
  },
  {
    key: 'team',
    title: '② 组建部门团队',
    desc: '一键部署行政人力、财务法务、销售客服、外贸供应链、研发运维等岗位模板',
    done: nonSystemAgents.value.length > 0,
    doneLabel: `已上岗 ${nonSystemAgents.value.length} 位员工`,
    todoLabel: '暂未组建部门',
    to: '/team?tab=members',
    cta: '去部署部门 →',
  },
  {
    key: 'kb',
    title: '③ 导入公司制度与知识库',
    desc: '批量上传员工手册、产品目录、报价表与 FAQ 到共享项目空间',
    done: projectCount.value > 0,
    doneLabel: `已有 ${projectCount.value} 个共享项目`,
    todoLabel: '待导入企业知识',
    to: '/automation?tab=enterprise',
    cta: '去导入知识 →',
  },
  {
    key: 'connect',
    title: '④ 接入办公渠道 / ERP 网关',
    desc: '绑定企业微信、钉钉、飞书，或挂载公司 ERP/CRM/OA 业务接口',
    done: channelTotal.value > 0 || connectorCount.value > 0,
    doneLabel: `${channelTotal.value} 渠道 · ${connectorCount.value} 接口`,
    todoLabel: '待接入办公系统',
    to: '/automation?tab=channels',
    cta: '去接入渠道 →',
  },
])

const completedSteps = computed(() => onboardingSteps.value.filter(s => s.done).length)

async function loadAll() {
  loading.value = true
  try {
    await agentStore.fetchAll()
    await Promise.allSettled([
      statsApi.get().then(r => { stats.value = r.data }).catch(() => {}),
      modelsApi.list().then(r => {
        const list = r.data ?? []
        modelCount.value = list.length
        const def = list.find((m: any) => m.isDefault) ?? list[0]
        defaultModelFailed.value = !!(def && def.status === 'error')
        defaultModelName.value = def ? (def.name || def.provider) : ''
      }).catch(() => { modelCount.value = 0 }),
      projectsApi.list().then(r => { projectCount.value = (r.data || []).length }).catch(() => {}),
      connectorsApi.list().then(r => { connectorCount.value = (r.data.connectors || []).length }).catch(() => {}),
      channelsOverviewApi.get().then(r => {
        channelCounts.value = r.data.counts || {}
        channelTotal.value = (r.data.channels || []).length
      }).catch(() => {}),
      runsApi.list({ limit: 50 }).then(r => {
        if (r.data?.stats) runStats.value = r.data.stats
      }).catch(() => {}),
    ])
  } finally {
    modelsLoading.value = false
    loading.value = false
  }
}

async function decideApproval(id: string, allow: boolean) {
  const ok = allow ? await approveReq(id, '仪表盘快速批准') : await denyReq(id, '仪表盘快速拒绝')
  if (ok) ElMessage.success(allow ? '已批准执行' : '已拒绝该操作')
}

function previewApproval(inp: any): string {
  if (!inp) return ''
  try {
    const s = typeof inp === 'string' ? inp : JSON.stringify(inp)
    return s.length > 80 ? s.slice(0, 80) + '…' : s
  } catch { return '' }
}

function policyLabel(profile?: string) {
  const map: Record<string, string> = {
    readonly: '只读咨询岗',
    office: '办公文秘岗',
    business: '业务集成岗',
    coding: '研发运维岗',
    messaging: '消息客服岗',
    minimal: '极简权限',
    full: '全量权限',
  }
  return map[profile || ''] || '继承全局'
}
function policyTagType(profile?: string): 'success' | 'warning' | 'info' | 'primary' {
  if (profile === 'readonly') return 'success'
  if (profile === 'office' || profile === 'business') return 'primary'
  if (profile === 'coding') return 'warning'
  return 'info'
}
function statusType(s: string) {
  return s === 'running' ? 'success' : s === 'stopped' ? 'danger' : 'info'
}
function statusLabel(s: string) {
  return s === 'running' ? '运行中' : s === 'stopped' ? '已停止' : '在岗待命'
}
function formatTokens(n: number): string {
  if (!n) return '0'
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}

onMounted(loadAll)
</script>

<style scoped>
.dashboard-page { display: flex; flex-direction: column; gap: 14px; }
.dash-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.dash-title { margin: 0 0 4px; font-size: 20px; font-weight: 700; color: #0f172a; }
.dash-sub { margin: 0; font-size: 13px; color: #64748b; }
.dash-actions { display: flex; align-items: center; gap: 8px; }

/* Approval alert */
.approval-alert-card {
  background: #fffbeb;
  border: 1px solid #f59e0b;
  border-radius: 10px;
  padding: 12px 16px;
}
.aa-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px; }
.aa-title { font-weight: 700; font-size: 14px; color: #92400e; }
.aa-list { display: flex; flex-direction: column; gap: 8px; }
.aa-row {
  display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap;
  background: #fff; border: 1px solid #fde68a; border-radius: 8px; padding: 8px 12px;
}
.aa-info { display: flex; align-items: center; gap: 8px; flex: 1; min-width: 0; }
.aa-tool { background: #f1f5f9; padding: 1px 6px; border-radius: 4px; font-size: 12px; }
.aa-preview { font-size: 12px; color: #475569; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.aa-btns { display: flex; gap: 6px; }

/* Onboarding 4-step checklist */
.onboard-card { border-radius: 10px; border: 1px solid #e2e8f0; }
.ob-header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 12px; }
.ob-title-group { display: flex; align-items: center; gap: 8px; }
.ob-title { font-size: 14px; font-weight: 700; color: #0f172a; }
.ob-steps { display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 10px; }
.ob-step {
  background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 12px;
  display: flex; flex-direction: column; justify-content: space-between; gap: 8px;
}
.ob-step.done { background: #f0fdf4; border-color: #bbf7d0; }
.ob-step-top { display: flex; align-items: center; gap: 8px; }
.ob-num {
  width: 20px; height: 20px; border-radius: 50%; background: #e2e8f0; color: #475569;
  font-size: 11px; font-weight: 700; display: inline-flex; align-items: center; justify-content: center;
}
.ob-step.done .ob-num { background: #16a34a; color: #fff; }
.ob-step-title { font-size: 13px; color: #0f172a; }
.ob-step-desc { font-size: 12px; color: #64748b; line-height: 1.45; }
.ob-step-foot { display: flex; align-items: center; justify-content: space-between; font-size: 11.5px; padding-top: 6px; border-top: 1px solid rgba(15,23,42,0.06); }
.ob-status { color: #64748b; }
.ob-step.done .ob-status { color: #15803d; font-weight: 600; }
.ob-link { color: #2563eb; text-decoration: none; font-weight: 600; }
.ob-link:hover { text-decoration: underline; }

.warn-model-banner { background: #fef2f2; border-color: #fca5a5; }
.warn-model-banner .no-model-banner-title { color: #991b1b; }
.warn-model-banner .no-model-banner-desc { color: #7f1d1d; }
.warn-model-banner .no-model-banner-btn { background: #ef4444; }
.no-model-banner {
  display: flex; align-items: center; justify-content: space-between; gap: 16px;
  padding: 12px 18px; background: #fff8e6; border: 1px solid #f5a623; border-radius: 10px;
}
.no-model-banner-left { display: flex; align-items: center; gap: 12px; }
.no-model-banner-icon { font-size: 22px; }
.no-model-banner-title { font-size: 14px; font-weight: 700; color: #b45309; }
.no-model-banner-desc { font-size: 12.5px; color: #92400e; margin-top: 2px; }
.no-model-banner-btn {
  padding: 7px 14px; background: #f59e0b; color: #fff; border-radius: 6px;
  font-size: 12.5px; font-weight: 600; text-decoration: none; white-space: nowrap;
}

.stat-card {
  border: 1px solid #ececec !important; border-radius: 10px !important;
  position: relative; overflow: hidden;
}
.stat-card::before {
  content: ''; position: absolute; left: 0; top: 0; bottom: 0; width: 3px;
  background: var(--stat-color, #cbd5e1);
}
.stat-card--members  { --stat-color: #6366f1; }
.stat-card--sessions { --stat-color: #10b981; }
.stat-card--messages { --stat-color: #f59e0b; }
.stat-card--tokens   { --stat-color: #3b82f6; }
.stat-card :deep(.el-card__body) { padding: 14px 18px !important; }
.stat-value { font-size: 24px; font-weight: 700; color: #0f172a; margin-top: 4px; }
.stat-label { font-size: 11.5px; color: #64748b; font-weight: 600; }
.stat-sub { font-size: 11.5px; color: #94a3b8; margin-top: 4px; }

.card-head-row { display: flex; justify-content: space-between; align-items: center; gap: 10px; }
.head-more { font-size: 12px; color: #2563eb; text-decoration: none; }
.head-more:hover { text-decoration: underline; }

.avatar-dot {
  width: 30px; height: 30px; border-radius: 50%;
  display: flex; align-items: center; justify-content: center;
  color: #fff; font-weight: 600; font-size: 13px; flex-shrink: 0;
}
</style>
