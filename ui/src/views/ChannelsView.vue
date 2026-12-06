<template>
  <div class="channels-page">
    <div class="ch-header">
      <div>
        <h2 class="ch-title">企业办公渠道中心</h2>
        <p class="ch-subtitle">
          把数字员工直接派驻到公司现有办公软件（企业微信、钉钉、飞书与网页客服），员工在群里 @ 即可协作，无需改变办公习惯。
        </p>
      </div>
      <div class="ch-head-actions">
        <el-button @click="loadOverview" :loading="loading">刷新状态</el-button>
        <el-button type="primary" @click="openBindDialog()">
          <el-icon><Plus /></el-icon> 为员工绑定渠道
        </el-button>
      </div>
    </div>

    <!-- 5 大企业办公渠道矩阵 -->
    <div class="platform-grid">
      <div v-for="p in platforms" :key="p.type" class="platform-card" :class="{ active: filterType === p.type }" @click="toggleFilter(p.type)">
        <div class="pf-top">
          <span class="pf-icon">{{ p.icon }}</span>
          <div class="pf-meta">
            <div class="pf-name">
              {{ p.label }}
              <el-tag v-if="p.badge" size="small" :type="p.badgeType" effect="plain">{{ p.badge }}</el-tag>
            </div>
            <div class="pf-desc">{{ p.desc }}</div>
          </div>
        </div>
        <div class="pf-foot">
          <span class="pf-count">已接入 <strong>{{ counts[p.type] || 0 }}</strong> 个</span>
          <el-button size="small" text type="primary" @click.stop="openBindDialog(p.type)">去绑定 →</el-button>
        </div>
      </div>
    </div>

    <!-- 全公司渠道绑定总览 -->
    <el-card shadow="never" class="overview-card">
      <template #header>
        <div class="ov-header">
          <div class="ov-title">
            <span>全员已绑定渠道（{{ filteredRows.length }}）</span>
            <el-tag v-if="filterType" size="small" closable @close="filterType = ''" style="margin-left:8px">
              仅看：{{ platformLabel(filterType) }}
            </el-tag>
          </div>
          <el-input
            v-model="searchQuery"
            placeholder="按成员名 / 渠道名搜索…"
            clearable
            size="small"
            style="width:220px"
          />
        </div>
      </template>

      <el-table :data="filteredRows" v-loading="loading" stripe empty-text="暂未绑定任何办公渠道，点击上方渠道卡片 30 秒完成接入">
        <el-table-column label="所属数字员工" width="180">
          <template #default="{ row }">
            <div class="agent-cell" @click="goAgentChannels(row.agentId)">
              <span class="agent-dot" :style="{ background: row.avatarColor || '#409eff' }">
                {{ row.agentName.slice(0, 1) }}
              </span>
              <span class="agent-link">{{ row.agentName }}</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="办公平台" width="130">
          <template #default="{ row }">
            <el-tag size="small" :type="platformTagType(row.type)" effect="light">
              {{ platformIcon(row.type) }} {{ platformLabel(row.type) }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column prop="name" label="渠道名称" min-width="150" />

        <el-table-column label="回调地址 / 入口链接" min-width="260">
          <template #default="{ row }">
            <div v-if="row.callbackUrl" class="cb-cell">
              <code class="cb-url" :title="row.callbackUrl">{{ row.callbackUrl }}</code>
              <el-button size="small" link type="primary" @click="copyText(row.callbackUrl)">复制</el-button>
            </div>
            <span v-else class="cb-hint">
              {{ row.type === 'feishu' ? '飞书长连接（免公网域名）' : row.type === 'telegram' ? 'Bot 长轮询' : '—' }}
            </span>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="100">
          <template #default="{ row }">
            <el-tag :type="!row.enabled ? 'info' : row.status === 'ok' ? 'success' : row.status === 'error' ? 'danger' : 'warning'" size="small">
              {{ !row.enabled ? '已停用' : row.status === 'ok' ? '已连通' : row.status === 'error' ? '异常' : '待测试' }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="190" fixed="right">
          <template #default="{ row }">
            <el-button size="small" :loading="testingKey === row.agentId + ':' + row.channelId" @click="testRow(row)">
              测试
            </el-button>
            <el-button size="small" type="primary" plain @click="goAgentChannels(row.agentId)">
              管理
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <!-- 一键为数字员工绑定企业渠道弹窗 -->
    <el-dialog v-model="bindDialogOpen" title="为数字员工绑定企业办公渠道" width="580px" destroy-on-close>
      <el-form :model="bindForm" label-width="130px">
        <el-form-item label="目标数字员工" required>
          <el-select v-model="bindForm.agentId" placeholder="选择要接入此渠道的数字员工" style="width:100%">
            <el-option v-for="a in agentOptions" :key="a.id" :label="`${a.name} (${a.id})`" :value="a.id" />
          </el-select>
        </el-form-item>

        <el-form-item label="办公平台" required>
          <el-select v-model="bindForm.type" style="width:100%">
            <el-option label="💼 企业微信（WeCom 自建应用）" value="wecom" />
            <el-option label="🔵 钉钉（DingTalk 企业机器人）" value="dingtalk" />
            <el-option label="🪶 飞书 / Lark（推荐长连接免公网）" value="feishu" />
            <el-option label="🌐 网页客服 / 公开嵌入链接" value="web" />
            <el-option label="✈️ Telegram Bot" value="telegram" />
          </el-select>
        </el-form-item>

        <el-form-item label="渠道名称" required>
          <el-input v-model="bindForm.name" placeholder="如：华东销售群钉钉助手 / 行政企微应用" />
        </el-form-item>

        <!-- 企业微信配置 -->
        <template v-if="bindForm.type === 'wecom'">
          <el-alert type="info" :closable="false" style="margin-bottom:14px">
            在企业微信管理后台 → 应用管理 → 自建应用 →「接收消息」中填入下方回调地址，保存即可自动完成 URL 验签与加密对话。
          </el-alert>
          <el-form-item label="回调地址（预览）">
            <div class="cb-preview">
              <code>{{ previewCallbackUrl }}</code>
              <el-button size="small" link type="primary" @click="copyText(previewCallbackUrl)">复制</el-button>
            </div>
          </el-form-item>
          <el-form-item label="企业 ID (CorpID)" required>
            <el-input v-model="bindForm.corpId" placeholder="wwxxxxxxxxxxxxxxxx" />
          </el-form-item>
          <el-form-item label="应用 AgentID" required>
            <el-input v-model="bindForm.wecomAgentId" placeholder="例如 1000002" />
          </el-form-item>
          <el-form-item label="应用 Secret" required>
            <el-input v-model="bindForm.corpSecret" type="password" show-password placeholder="自建应用 Secret" />
          </el-form-item>
          <el-form-item label="回调 Token" required>
            <el-input v-model="bindForm.token" type="password" show-password placeholder="接收消息配置中的 Token" />
          </el-form-item>
          <el-form-item label="EncodingAESKey" required>
            <el-input v-model="bindForm.encodingAESKey" type="password" show-password placeholder="43 位随机加解密密钥" />
          </el-form-item>
          <el-form-item label="成员白名单">
            <el-input v-model="bindForm.allowedFrom" placeholder="企微成员 UserID（逗号分隔，留空默认全员可用）" />
          </el-form-item>
        </template>

        <!-- 钉钉配置 -->
        <template v-else-if="bindForm.type === 'dingtalk'">
          <el-alert type="info" :closable="false" style="margin-bottom:14px">
            在钉钉开放平台 → 企业内部应用 → 机器人 →「消息接收地址」填入下方回调 URL，ZyHive 会自动用 AppSecret 做 HMAC-SHA256 签名校验并通过 sessionWebhook 回复。
          </el-alert>
          <el-form-item label="回调地址（预览）">
            <div class="cb-preview">
              <code>{{ previewCallbackUrl }}</code>
              <el-button size="small" link type="primary" @click="copyText(previewCallbackUrl)">复制</el-button>
            </div>
          </el-form-item>
          <el-form-item label="AppSecret" required>
            <el-input v-model="bindForm.appSecret" type="password" show-password placeholder="用于校验钉钉回调 sign 头" />
          </el-form-item>
          <el-form-item label="AppKey（可选）">
            <el-input v-model="bindForm.appKey" placeholder="便于记录对应的钉钉应用" />
          </el-form-item>
          <el-form-item label="员工白名单">
            <el-input v-model="bindForm.allowedFrom" placeholder="钉钉 staffId（逗号分隔，留空默认全员可用）" />
          </el-form-item>
        </template>

        <!-- 飞书配置 -->
        <template v-else-if="bindForm.type === 'feishu'">
          <el-alert type="success" :closable="false" style="margin-bottom:14px">
            飞书支持官方长连接模式，公司内网服务器无需申请公网 IP 即可实时收发消息。保存后可到成员详情页使用 4 步向导检测权限。
          </el-alert>
          <el-form-item label="App ID" required>
            <el-input v-model="bindForm.appId" placeholder="cli_xxxxxxxxxxxxxxxx" />
          </el-form-item>
          <el-form-item label="App Secret" required>
            <el-input v-model="bindForm.appSecret" type="password" show-password />
          </el-form-item>
          <el-form-item label="成员白名单">
            <el-input v-model="bindForm.allowedFrom" placeholder="飞书 Open ID（留空进入配对审批模式）" />
          </el-form-item>
        </template>

        <!-- 网页客服 -->
        <template v-else-if="bindForm.type === 'web'">
          <el-form-item label="页面标题">
            <el-input v-model="bindForm.webTitle" placeholder="如：公司内部制度咨询台" />
          </el-form-item>
          <el-form-item label="欢迎语">
            <el-input v-model="bindForm.webWelcome" placeholder="您好，请问有什么可以帮您？" />
          </el-form-item>
          <el-form-item label="访问密码">
            <el-input v-model="bindForm.webPassword" type="password" show-password placeholder="留空则免密访问" />
          </el-form-item>
        </template>

        <!-- Telegram -->
        <template v-else-if="bindForm.type === 'telegram'">
          <el-form-item label="Bot Token" required>
            <el-input v-model="bindForm.botToken" type="password" show-password placeholder="从 @BotFather 获取" />
          </el-form-item>
          <el-form-item label="白名单用户 ID">
            <el-input v-model="bindForm.allowedFrom" placeholder="Telegram 数字 ID（逗号分隔）" />
          </el-form-item>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="bindDialogOpen = false">取消</el-button>
        <el-button type="primary" :loading="bindSaving" @click="submitBind">保存并接入</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  agents as agentsApi,
  agentChannels as agentChannelsApi,
  channelsOverviewApi,
  type AgentInfo,
  type ChannelEntry,
  type ChannelOverviewItem,
} from '../api'

const router = useRouter()
const loading = ref(false)
const baseUrl = ref('')
const counts = ref<Record<string, number>>({})
const rows = ref<ChannelOverviewItem[]>([])
const agentOptions = ref<AgentInfo[]>([])
const filterType = ref('')
const searchQuery = ref('')
const testingKey = ref('')

const platforms = [
  { type: 'wecom', label: '企业微信', icon: '💼', badge: '国内政企首选', badgeType: 'success' as const, desc: 'AES-256-CBC 官方加密回调，员工微信内直接对话' },
  { type: 'dingtalk', label: '钉钉', icon: '🔵', badge: '制造业 / SME', badgeType: 'primary' as const, desc: '群机器人 & 内部应用，HMAC 签名校验 + Markdown 回复' },
  { type: 'feishu', label: '飞书 / Lark', icon: '🪶', badge: '免公网长连接', badgeType: 'warning' as const, desc: 'WebSocket 双向长连接，支持内网零公网 IP 直接接入' },
  { type: 'web', label: '网页客服', icon: '🌐', badge: '可嵌 OA / 官网', badgeType: 'info' as const, desc: '独立对话页 / iframe 嵌入，支持密码保护与只读安全隔离' },
  { type: 'telegram', label: 'Telegram', icon: '✈️', badge: '出海 / 外贸', badgeType: 'info' as const, desc: '跨境外贸团队常用，支持白名单与文件收发' },
]

const filteredRows = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return rows.value.filter(r => {
    if (filterType.value && r.type !== filterType.value) return false
    if (!q) return true
    return r.agentName.toLowerCase().includes(q) || r.name.toLowerCase().includes(q) || r.type.toLowerCase().includes(q)
  })
})

function toggleFilter(t: string) {
  filterType.value = filterType.value === t ? '' : t
}

function platformLabel(t: string) {
  const map: Record<string, string> = { wecom: '企业微信', dingtalk: '钉钉', feishu: '飞书', web: '网页客服', telegram: 'Telegram' }
  return map[t] || t
}
function platformIcon(t: string) {
  const map: Record<string, string> = { wecom: '💼', dingtalk: '🔵', feishu: '🪶', web: '🌐', telegram: '✈️' }
  return map[t] || '🔌'
}
function platformTagType(t: string): 'primary' | 'success' | 'warning' | 'info' {
  if (t === 'wecom') return 'success'
  if (t === 'dingtalk' || t === 'feishu') return 'primary'
  if (t === 'web') return 'warning'
  return 'info'
}

function copyText(text: string) {
  navigator.clipboard?.writeText(text).then(() => ElMessage.success('已复制到剪贴板'))
}

function goAgentChannels(agentId: string) {
  router.push({ path: `/agents/${agentId}`, query: { tab: 'channels' } })
}

async function loadOverview() {
  loading.value = true
  try {
    const [ov, agRes] = await Promise.all([
      channelsOverviewApi.get(),
      agentsApi.list(),
    ])
    baseUrl.value = ov.data.baseUrl || window.location.origin
    counts.value = ov.data.counts || {}
    rows.value = ov.data.channels || []
    agentOptions.value = (agRes.data || []).filter(a => !a.system)
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || '加载渠道列表失败')
  } finally {
    loading.value = false
  }
}

async function testRow(row: ChannelOverviewItem) {
  const key = `${row.agentId}:${row.channelId}`
  testingKey.value = key
  try {
    const res = await agentChannelsApi.test(row.agentId, row.channelId)
    if (res.data.valid) {
      ElMessage.success(res.data.botName ? `连通成功：${res.data.botName}` : '渠道配置校验通过')
    } else {
      ElMessage.error(res.data.error || '连通测试失败')
    }
    await loadOverview()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || '测试失败')
  } finally {
    testingKey.value = ''
  }
}

// ── 快速绑定弹窗 ─────────────────────────────────────────────────────────────
const bindDialogOpen = ref(false)
const bindSaving = ref(false)
const bindChannelId = ref('')
const bindForm = reactive({
  agentId: '',
  type: 'wecom',
  name: '',
  corpId: '',
  corpSecret: '',
  wecomAgentId: '',
  token: '',
  encodingAESKey: '',
  appKey: '',
  appId: '',
  appSecret: '',
  botToken: '',
  allowedFrom: '',
  webTitle: '',
  webWelcome: '',
  webPassword: '',
})

const previewCallbackUrl = computed(() => {
  const origin = (baseUrl.value || window.location.origin).replace(/\/$/, '')
  const aid = bindForm.agentId || '<员工ID>'
  const cid = bindChannelId.value || `${bindForm.type}-ch`
  if (bindForm.type === 'wecom') return `${origin}/wecom/callback/${aid}/${cid}`
  if (bindForm.type === 'dingtalk') return `${origin}/dingtalk/callback/${aid}/${cid}`
  return origin
})

function openBindDialog(presetType?: string) {
  const t = presetType || 'wecom'
  bindChannelId.value = `${t}-${Date.now().toString(36)}`
  Object.assign(bindForm, {
    agentId: agentOptions.value[0]?.id || '',
    type: t,
    name: `${platformLabel(t)}助手`,
    corpId: '',
    corpSecret: '',
    wecomAgentId: '',
    token: '',
    encodingAESKey: '',
    appKey: '',
    appId: '',
    appSecret: '',
    botToken: '',
    allowedFrom: '',
    webTitle: '',
    webWelcome: '',
    webPassword: '',
  })
  bindDialogOpen.value = true
}

async function submitBind() {
  if (!bindForm.agentId || !bindForm.name.trim()) {
    ElMessage.warning('请选择数字员工并填写渠道名称')
    return
  }
  const cfg: Record<string, string> = {}
  if (bindForm.type === 'wecom') {
    if (!bindForm.corpId || !bindForm.corpSecret || !bindForm.wecomAgentId || !bindForm.token || !bindForm.encodingAESKey) {
      ElMessage.warning('请完整填写企业微信 CorpID、AgentID、Secret、Token 和 EncodingAESKey')
      return
    }
    cfg.corpId = bindForm.corpId.trim()
    cfg.corpSecret = bindForm.corpSecret.trim()
    cfg.agentId = bindForm.wecomAgentId.trim()
    cfg.token = bindForm.token.trim()
    cfg.encodingAESKey = bindForm.encodingAESKey.trim()
    if (bindForm.allowedFrom.trim()) cfg.allowedFrom = bindForm.allowedFrom.trim()
  } else if (bindForm.type === 'dingtalk') {
    if (!bindForm.appSecret.trim()) {
      ElMessage.warning('请填写钉钉机器人 AppSecret')
      return
    }
    cfg.appSecret = bindForm.appSecret.trim()
    if (bindForm.appKey.trim()) cfg.appKey = bindForm.appKey.trim()
    if (bindForm.allowedFrom.trim()) cfg.allowedFrom = bindForm.allowedFrom.trim()
  } else if (bindForm.type === 'feishu') {
    if (!bindForm.appId.trim() || !bindForm.appSecret.trim()) {
      ElMessage.warning('请填写飞书 App ID 和 App Secret')
      return
    }
    cfg.appId = bindForm.appId.trim()
    cfg.appSecret = bindForm.appSecret.trim()
    if (bindForm.allowedFrom.trim()) cfg.allowedFrom = bindForm.allowedFrom.trim()
  } else if (bindForm.type === 'web') {
    if (bindForm.webTitle.trim()) cfg.title = bindForm.webTitle.trim()
    if (bindForm.webWelcome.trim()) cfg.welcomeMsg = bindForm.webWelcome.trim()
    if (bindForm.webPassword.trim()) cfg.password = bindForm.webPassword.trim()
  } else if (bindForm.type === 'telegram') {
    if (!bindForm.botToken.trim()) {
      ElMessage.warning('请填写 Telegram Bot Token')
      return
    }
    cfg.botToken = bindForm.botToken.trim()
    if (bindForm.allowedFrom.trim()) cfg.allowedFrom = bindForm.allowedFrom.trim()
  }

  bindSaving.value = true
  try {
    const existingRes = await agentChannelsApi.list(bindForm.agentId)
    const existing: ChannelEntry[] = existingRes.data || []
    const entry: ChannelEntry = {
      id: bindChannelId.value || `${bindForm.type}-${Date.now().toString(36)}`,
      name: bindForm.name.trim(),
      type: bindForm.type,
      enabled: true,
      status: 'untested',
      config: cfg,
    }
    await agentChannelsApi.set(bindForm.agentId, [...existing, entry])
    ElMessage.success('渠道已绑定！如配置了企微/钉钉，请将回调地址粘贴至对应管理后台')
    bindDialogOpen.value = false
    await loadOverview()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || '绑定失败')
  } finally {
    bindSaving.value = false
  }
}

onMounted(loadOverview)
</script>

<style scoped>
.channels-page { display: flex; flex-direction: column; gap: 18px; }
.ch-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; flex-wrap: wrap; }
.ch-title { margin: 0 0 4px; font-size: 20px; font-weight: 700; color: #0f172a; }
.ch-subtitle { margin: 0; font-size: 13px; color: #64748b; }
.ch-head-actions { display: flex; gap: 8px; }

.platform-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 12px;
}
.platform-card {
  background: #fff;
  border: 1px solid #e2e8f0;
  border-radius: 10px;
  padding: 14px;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 10px;
  transition: border-color .15s, box-shadow .15s;
}
.platform-card:hover { border-color: #94a3b8; }
.platform-card.active { border-color: #2563eb; box-shadow: 0 0 0 2px rgba(37, 99, 235, 0.12); }
.pf-top { display: flex; gap: 10px; align-items: flex-start; }
.pf-icon { font-size: 24px; line-height: 1; }
.pf-meta { flex: 1; min-width: 0; }
.pf-name { display: flex; align-items: center; gap: 6px; font-weight: 600; font-size: 14px; color: #0f172a; margin-bottom: 4px; flex-wrap: wrap; }
.pf-desc { font-size: 12px; color: #64748b; line-height: 1.45; }
.pf-foot { display: flex; align-items: center; justify-content: space-between; padding-top: 8px; border-top: 1px solid #f1f5f9; font-size: 12px; color: #64748b; }

.overview-card { border-radius: 10px; }
.ov-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.ov-title { font-weight: 600; font-size: 14px; color: #0f172a; display: flex; align-items: center; }

.agent-cell { display: inline-flex; align-items: center; gap: 8px; cursor: pointer; }
.agent-dot {
  width: 24px; height: 24px; border-radius: 50%;
  color: #fff; font-size: 12px; font-weight: 700;
  display: inline-flex; align-items: center; justify-content: center;
}
.agent-link { color: #2563eb; font-weight: 500; }
.agent-link:hover { text-decoration: underline; }

.cb-cell { display: flex; align-items: center; gap: 6px; }
.cb-url {
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 4px;
  padding: 2px 6px;
  font-size: 11.5px;
  color: #334155;
  max-width: 260px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cb-hint { font-size: 12px; color: #94a3b8; }
.cb-preview {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 6px;
  padding: 6px 10px;
}
.cb-preview code { font-size: 12px; color: #0f172a; word-break: break-all; }
</style>
