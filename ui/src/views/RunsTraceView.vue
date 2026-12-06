<template>
  <div class="runs-trace-view">
    <div class="page-header">
      <div>
        <h2>⚡ 运行追踪（Durable Runs &amp; Trace）</h2>
        <p class="subtitle">
          SQLite WAL 持久化运行账本 · 每次模型推理、工具调用、上下文压缩的耗时瀑布图与 OpenTelemetry 导出
        </p>
      </div>
      <div style="display:flex;align-items:center;gap:8px">
        <el-radio-group :model-value="currency" size="small" @update:model-value="(v: any) => setCurrency(v)">
          <el-radio-button value="CNY">¥ CNY</el-radio-button>
          <el-radio-button value="USD">$ USD</el-radio-button>
        </el-radio-group>
        <el-button size="small" :loading="loading" @click="loadRuns">
          <el-icon><Refresh /></el-icon> 刷新
        </el-button>
      </div>
    </div>

    <!-- KPI Cards -->
    <div class="kpi-grid">
      <div class="kpi-card">
        <div class="kpi-label">最近运行数</div>
        <div class="kpi-value">{{ stats.totalRuns }}</div>
        <div class="kpi-sub">
          成功 {{ stats.succeeded }} · 失败 {{ stats.failed }} · 中断 {{ stats.interrupted }}
        </div>
      </div>
      <div class="kpi-card">
        <div class="kpi-label">成功率</div>
        <div class="kpi-value" :class="{ good: successRate >= 90, warn: successRate < 90 && stats.totalRuns > 0 }">
          {{ stats.totalRuns > 0 ? `${successRate.toFixed(1)}%` : '—' }}
        </div>
        <div class="kpi-sub">运行中 {{ stats.running }}</div>
      </div>
      <div class="kpi-card">
        <div class="kpi-label">Prompt 缓存命中率</div>
        <div class="kpi-value accent">
          {{ (stats.cacheHitRate * 100).toFixed(1) }}%
        </div>
        <div class="kpi-sub">
          命中 {{ formatTokens(stats.totalCacheReadTokens) }} tokens
        </div>
      </div>
      <div class="kpi-card">
        <div class="kpi-label">估算成本（{{ currency }}）</div>
        <div class="kpi-value">{{ formatEstimatedCost(stats.totalCostUsd, 4) }}</div>
        <div class="kpi-sub">
          输入 {{ formatTokens(stats.totalInputTokens) }} / 输出 {{ formatTokens(stats.totalOutputTokens) }}
        </div>
      </div>
      <div class="kpi-card">
        <div class="kpi-label">平均耗时</div>
        <div class="kpi-value">{{ formatDuration(stats.avgDurationMs) }}</div>
        <div class="kpi-sub">单次端到端响应</div>
      </div>
    </div>

    <!-- Filter Bar -->
    <div class="filter-bar">
      <el-select v-model="filterAgent" placeholder="全部成员" clearable size="small" style="width: 180px" @change="loadRuns">
        <el-option v-for="ag in agents" :key="ag.id" :label="ag.name" :value="ag.id" />
      </el-select>
      <el-select v-model="filterStatus" placeholder="全部状态" clearable size="small" style="width: 150px" @change="loadRuns">
        <el-option label="成功 (succeeded)" value="succeeded" />
        <el-option label="运行中 (running)" value="running" />
        <el-option label="失败 (failed)" value="failed" />
        <el-option label="已中断 (interrupted)" value="interrupted" />
        <el-option label="已取消 (cancelled)" value="cancelled" />
      </el-select>
      <el-select v-model="limit" size="small" style="width: 110px" @change="loadRuns">
        <el-option :value="30" label="最近 30 条" />
        <el-option :value="50" label="最近 50 条" />
        <el-option :value="100" label="最近 100 条" />
      </el-select>
    </div>

    <!-- Runs Table -->
    <el-table
      :data="runs"
      v-loading="loading"
      stripe
      size="small"
      style="width: 100%"
      class="runs-table"
      @row-click="openDetail"
    >
      <el-table-column label="时间" width="150">
        <template #default="{ row }">
          <span class="mono">{{ formatTime(row.startedAt) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="成员 / 来源" width="170">
        <template #default="{ row }">
          <div class="agent-cell">
            <strong>{{ agentName(row.agentId) }}</strong>
            <el-tag size="small" effect="plain" type="info">{{ row.source }}</el-tag>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="模型" width="175" show-overflow-tooltip>
        <template #default="{ row }">
          <code class="model-code">{{ row.model || '-' }}</code>
        </template>
      </el-table-column>
      <el-table-column label="输入 Prompt" min-width="220" show-overflow-tooltip>
        <template #default="{ row }">
          <span>{{ row.prompt || '(空)' }}</span>
        </template>
      </el-table-column>
      <el-table-column label="Token / 缓存" width="180">
        <template #default="{ row }">
          <div class="token-cell">
            <span>{{ formatTokens(row.inputTokens) }}↑ / {{ formatTokens(row.outputTokens) }}↓</span>
            <el-tag v-if="row.cacheReadTokens > 0" size="small" type="success" effect="light">
              缓存 {{ formatTokens(row.cacheReadTokens) }}
            </el-tag>
          </div>
        </template>
      </el-table-column>
      <el-table-column :label="`成本 (${currency})`" width="96">
        <template #default="{ row }">
          <span class="mono">{{ formatEstimatedCost(row.costUsd, 4) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="耗时" width="90">
        <template #default="{ row }">
          <span class="mono">{{ formatDuration(row.durationMs) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="状态" width="100">
        <template #default="{ row }">
          <el-tag :type="statusTagType(row.status)" size="small" effect="light">
            {{ statusLabel(row.status) }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="120" fixed="right">
        <template #default="{ row }">
          <el-button size="small" link type="primary" @click.stop="openDetail(row)">瀑布图</el-button>
          <el-button
            v-if="canRetry(row.status)"
            size="small"
            link
            type="warning"
            :loading="retryingId === row.id"
            @click.stop="retryRun(row)"
          >
            重试
          </el-button>
        </template>
      </el-table-column>
    </el-table>

    <el-empty v-if="!loading && runs.length === 0" description="暂无持久化运行记录，向任意成员发送消息后将自动采集 Trace" />

    <!-- Waterfall Detail Drawer -->
    <el-drawer
      v-model="drawerOpen"
      :title="detail ? `Trace · ${detail.run.id}` : 'Trace 详情'"
      direction="rtl"
      size="760px"
      destroy-on-close
    >
      <div v-if="detailLoading" class="drawer-state">加载 Trace 中…</div>
      <div v-else-if="detail" class="trace-drawer">
        <!-- Summary Meta -->
        <div class="meta-card">
          <div class="meta-row">
            <div><span class="meta-k">成员</span><strong>{{ agentName(detail.run.agentId) }}</strong> <code>({{ detail.run.agentId }})</code></div>
            <div><span class="meta-k">状态</span><el-tag :type="statusTagType(detail.run.status)" size="small">{{ statusLabel(detail.run.status) }}</el-tag></div>
            <div><span class="meta-k">来源</span><code>{{ detail.run.source }}</code></div>
            <div><span class="meta-k">模型</span><code>{{ detail.run.model || '-' }}</code></div>
            <div><span class="meta-k">总耗时</span><span class="mono">{{ formatDuration(detail.run.durationMs) }}</span></div>
            <div><span class="meta-k">成本</span><span class="mono">${{ detail.run.costUsd.toFixed(5) }}</span></div>
          </div>
          <div class="meta-actions">
            <el-button size="small" @click="copyOTelTrace(detail.run.id)">
              📋 复制 OTel Trace JSON
            </el-button>
            <el-button
              v-if="canRetry(detail.run.status)"
              size="small"
              type="warning"
              plain
              :loading="retryingId === detail.run.id"
              @click="retryRun(detail.run)"
            >
              ↻ 重新派发此任务
            </el-button>
          </div>
        </div>

        <el-alert
          v-if="detail.run.error"
          :title="detail.run.error"
          type="error"
          :closable="false"
          show-icon
          style="margin-bottom: 14px"
        />

        <!-- Prompt -->
        <div class="section-box">
          <div class="section-title">原始指令 (Prompt)</div>
          <pre class="preview-pre">{{ detail.run.prompt }}</pre>
        </div>

        <!-- Step Waterfall -->
        <div class="section-box">
          <div class="section-title">
            <span>执行步骤瀑布图（共 {{ detail.steps.length }} 步）</span>
            <span class="legend">
              <i class="dot model" /> 模型推理
              <i class="dot tool" /> 工具调用
              <i class="dot compaction" /> 上下文压缩
            </span>
          </div>

          <div v-if="detail.steps.length === 0" class="empty-steps">无子步骤记录</div>
          <div v-else class="waterfall-list">
            <div v-for="st in detail.steps" :key="st.id" class="wf-item">
              <div class="wf-header" @click="toggleStep(st.id)">
                <div class="wf-name">
                  <span class="seq-badge">#{{ st.seq }}</span>
                  <span class="kind-pill" :class="st.kind">{{ st.kind }}</span>
                  <code class="step-name">{{ st.name }}</code>
                  <el-tag v-if="st.status === 'failed'" type="danger" size="small">失败</el-tag>
                </div>
                <div class="wf-metrics">
                  <span v-if="st.inputTokens || st.outputTokens" class="tok-pill">
                    {{ formatTokens(st.inputTokens || 0) }}↑ {{ formatTokens(st.outputTokens || 0) }}↓
                  </span>
                  <span v-if="st.cacheReadTokens" class="cache-pill">
                    ⚡{{ formatTokens(st.cacheReadTokens) }}
                  </span>
                  <span class="dur-text">{{ formatDuration(st.durationMs) }}</span>
                </div>
              </div>

              <!-- Relative Waterfall Bar -->
              <div class="wf-track" @click="toggleStep(st.id)">
                <div
                  class="wf-bar"
                  :class="[st.kind, { failed: st.status === 'failed' }]"
                  :style="barStyle(detail.run, st)"
                />
              </div>

              <!-- Expandable I/O Preview -->
              <div v-if="expandedSteps.has(st.id)" class="wf-detail">
                <div v-if="st.error" class="step-err">错误：{{ st.error }}</div>
                <div v-if="st.inputPreview">
                  <div class="io-label">INPUT</div>
                  <pre class="preview-pre small">{{ st.inputPreview }}</pre>
                </div>
                <div v-if="st.outputPreview">
                  <div class="io-label">OUTPUT</div>
                  <pre class="preview-pre small">{{ st.outputPreview }}</pre>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- Latest Checkpoint -->
        <div v-if="detail.checkpoint" class="section-box">
          <div class="section-title">
            <span>最新检查点 (Checkpoint · Step #{{ detail.checkpoint.stepSeq }})</span>
            <span class="mono muted">{{ formatTime(detail.checkpoint.updatedAt) }}</span>
          </div>
          <pre class="preview-pre small">{{ prettyJSON(detail.checkpoint.stateJson) }}</pre>
        </div>
      </div>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import {
  agents as agentsApi,
  runsApi,
  type AgentInfo,
  type DurableRun,
  type RunDetail,
  type RunStep,
  type RunSummaryStats,
} from '../api'
import { useCurrencyDisplay } from '../composables/useCurrencyDisplay'

const { currency, setCurrency, formatEstimatedCost } = useCurrencyDisplay()

const loading = ref(false)
const runs = ref<DurableRun[]>([])
const agents = ref<AgentInfo[]>([])
const stats = ref<RunSummaryStats>({
  totalRuns: 0,
  succeeded: 0,
  failed: 0,
  interrupted: 0,
  running: 0,
  totalCostUsd: 0,
  totalInputTokens: 0,
  totalOutputTokens: 0,
  totalCacheReadTokens: 0,
  cacheHitRate: 0,
  avgDurationMs: 0,
})

const filterAgent = ref('')
const filterStatus = ref('')
const limit = ref(50)

const drawerOpen = ref(false)
const detailLoading = ref(false)
const detail = ref<RunDetail | null>(null)
const expandedSteps = ref<Set<string>>(new Set())
const retryingId = ref('')

const successRate = computed(() => {
  if (stats.value.totalRuns === 0) return 0
  return (stats.value.succeeded / stats.value.totalRuns) * 100
})

function agentName(id: string): string {
  const found = agents.value.find(a => a.id === id)
  return found ? found.name : id
}

function canRetry(status: DurableRun['status']): boolean {
  return status === 'interrupted' || status === 'failed' || status === 'cancelled'
}

function statusTagType(status: DurableRun['status']): 'success' | 'danger' | 'warning' | 'info' | 'primary' {
  switch (status) {
    case 'succeeded': return 'success'
    case 'failed': return 'danger'
    case 'interrupted': return 'warning'
    case 'running':
    case 'waiting_approval': return 'primary'
    default: return 'info'
  }
}

function statusLabel(status: DurableRun['status']): string {
  const map: Record<string, string> = {
    queued: '排队中',
    running: '运行中',
    waiting_approval: '待审批',
    succeeded: '成功',
    failed: '失败',
    interrupted: '已中断',
    cancelled: '已取消',
  }
  return map[status] || status
}

function formatTime(ms: number): string {
  if (!ms) return '-'
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function formatDuration(ms: number): string {
  if (!ms || ms < 0) return '0 ms'
  if (ms < 1000) return `${ms} ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(2)} s`
  return `${(ms / 60_000).toFixed(1)} min`
}

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`
  return String(n)
}

function prettyJSON(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

function barStyle(run: DurableRun, step: RunStep) {
  const total = Math.max(run.durationMs || (run.finishedAt - run.startedAt), 1)
  const offset = Math.max(0, step.startedAt - run.startedAt)
  const dur = Math.max(step.durationMs || (step.finishedAt - step.startedAt), 1)
  const leftPct = Math.min(96, (offset / total) * 100)
  const widthPct = Math.max(2, Math.min(100 - leftPct, (dur / total) * 100))
  return {
    left: `${leftPct.toFixed(2)}%`,
    width: `${widthPct.toFixed(2)}%`,
  }
}

function toggleStep(id: string) {
  const next = new Set(expandedSteps.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expandedSteps.value = next
}

async function loadRuns() {
  loading.value = true
  try {
    const res = await runsApi.list({
      agentId: filterAgent.value || undefined,
      status: filterStatus.value || undefined,
      limit: limit.value,
    })
    runs.value = res.data.runs || []
    stats.value = res.data.stats || stats.value
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '加载运行记录失败')
  } finally {
    loading.value = false
  }
}

async function openDetail(row: DurableRun) {
  drawerOpen.value = true
  detailLoading.value = true
  detail.value = null
  expandedSteps.value = new Set()
  try {
    const res = await runsApi.get(row.id)
    detail.value = res.data
    // Auto-expand failed steps for immediate diagnosis
    const failed = new Set<string>()
    for (const s of res.data.steps || []) {
      if (s.status === 'failed') failed.add(s.id)
    }
    expandedSteps.value = failed
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '加载 Trace 详情失败')
  } finally {
    detailLoading.value = false
  }
}

async function copyOTelTrace(runId: string) {
  try {
    const res = await runsApi.trace(runId)
    await navigator.clipboard.writeText(JSON.stringify(res.data, null, 2))
    ElMessage.success('已复制 OpenTelemetry Trace JSON 到剪贴板')
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '导出 OTel Trace 失败')
  }
}

async function retryRun(row: DurableRun) {
  retryingId.value = row.id
  try {
    const res = await runsApi.retry(row.id)
    ElMessage.success(`已重新派发后台任务：${res.data.taskId}`)
    await loadRuns()
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '重试失败')
  } finally {
    retryingId.value = ''
  }
}

onMounted(async () => {
  try {
    const agRes = await agentsApi.list()
    agents.value = agRes.data || []
  } catch {
    // non-fatal
  }
  await loadRuns()
})
</script>

<style scoped>
.runs-trace-view {
  padding: 4px 0;
}

.page-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 16px;
}

.page-header h2 {
  margin: 0 0 4px;
  font-size: 18px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.subtitle {
  margin: 0;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(175px, 1fr));
  gap: 12px;
  margin-bottom: 16px;
}

.kpi-card {
  background: var(--el-bg-color-overlay);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  padding: 12px 14px;
}

.kpi-label {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin-bottom: 6px;
}

.kpi-value {
  font-size: 22px;
  font-weight: 700;
  color: var(--el-text-color-primary);
  font-variant-numeric: tabular-nums;
}

.kpi-value.good {
  color: #16a34a;
}

.kpi-value.warn {
  color: #d97706;
}

.kpi-value.accent {
  color: #4f46e5;
}

.kpi-sub {
  margin-top: 4px;
  font-size: 11px;
  color: var(--el-text-color-secondary);
}

.filter-bar {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}

.runs-table :deep(.el-table__row) {
  cursor: pointer;
}

.agent-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}

.token-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
}

.model-code {
  font-size: 11px;
  color: var(--el-text-color-regular);
}

.drawer-state {
  padding: 24px;
  color: var(--el-text-color-secondary);
}

.meta-card {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  padding: 12px 14px;
  margin-bottom: 14px;
  background: var(--el-fill-color-blank);
}

.meta-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 16px;
  font-size: 13px;
}

.meta-k {
  color: var(--el-text-color-secondary);
  margin-right: 6px;
}

.meta-actions {
  display: flex;
  gap: 8px;
  margin-top: 12px;
  padding-top: 10px;
  border-top: 1px solid var(--el-border-color-extra-light);
}

.section-box {
  margin-bottom: 16px;
}

.section-title {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 13px;
  font-weight: 600;
  margin-bottom: 8px;
  color: var(--el-text-color-primary);
}

.legend {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 11px;
  font-weight: 400;
  color: var(--el-text-color-secondary);
}

.dot {
  display: inline-block;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  margin-right: 3px;
}

.dot.model { background: #6366f1; }
.dot.tool { background: #10b981; }
.dot.compaction { background: #f59e0b; }

.preview-pre {
  margin: 0;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--el-fill-color-light);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  white-space: pre-wrap;
  word-break: break-word;
  max-height: 220px;
  overflow: auto;
}

.preview-pre.small {
  font-size: 11px;
  max-height: 180px;
}

.waterfall-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.wf-item {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  padding: 8px 10px;
  background: var(--el-bg-color-overlay);
}

.wf-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  margin-bottom: 6px;
}

.wf-name {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.seq-badge {
  font-family: ui-monospace, monospace;
  font-size: 11px;
  color: var(--el-text-color-secondary);
}

.kind-pill {
  font-size: 10px;
  font-weight: 600;
  text-transform: uppercase;
  padding: 1px 6px;
  border-radius: 4px;
  color: #fff;
}

.kind-pill.model { background: #6366f1; }
.kind-pill.tool { background: #10b981; }
.kind-pill.compaction { background: #f59e0b; }
.kind-pill.approval { background: #ec4899; }

.step-name {
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.wf-metrics {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 11px;
  flex-shrink: 0;
}

.tok-pill {
  color: var(--el-text-color-secondary);
  font-variant-numeric: tabular-nums;
}

.cache-pill {
  color: #16a34a;
  font-weight: 600;
}

.dur-text {
  font-family: ui-monospace, monospace;
  font-weight: 600;
}

.wf-track {
  position: relative;
  height: 8px;
  border-radius: 4px;
  background: var(--el-fill-color-light);
  overflow: hidden;
  cursor: pointer;
}

.wf-bar {
  position: absolute;
  top: 0;
  bottom: 0;
  border-radius: 4px;
  background: #6366f1;
}

.wf-bar.tool { background: #10b981; }
.wf-bar.compaction { background: #f59e0b; }
.wf-bar.failed { background: #ef4444; }

.wf-detail {
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px dashed var(--el-border-color-lighter);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.step-err {
  color: #ef4444;
  font-size: 12px;
  font-weight: 500;
}

.io-label {
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 0.05em;
  color: var(--el-text-color-secondary);
  margin-bottom: 4px;
}

.empty-steps, .muted {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
</style>
