import axios from 'axios'
import { apiURL, getAPIBaseURL } from './base'

const api = axios.create()

api.interceptors.request.use(cfg => {
  // 登录页可在当前模块加载后切换服务器，因此每次请求都重新读取地址。
  cfg.baseURL = getAPIBaseURL()
  const token = localStorage.getItem('aipanel_token')
  if (token) cfg.headers.Authorization = `Bearer ${token}`
  return cfg
})

api.interceptors.response.use(
  res => res,
  err => {
    if (err.response?.status === 401) {
      localStorage.removeItem('aipanel_token')
      // Avoid redirect loop: only navigate away if not already on /login
      if (!window.location.pathname.startsWith('/login')) {
        window.location.href = '/login'
      }
    }
    return Promise.reject(err)
  }
)

// ── Types ────────────────────────────────────────────────────────────────

export interface ToolPolicy {
  profile?: 'full' | 'coding' | 'messaging' | 'minimal' | 'readonly' | 'office' | 'business'
  allow?: string[]
  deny?: string[]
  // F-01 (26.5.12v1): tools listed here trigger human approval before running.
  ask?: string[]
}

export interface HeartbeatConfig {
  enabled: boolean
  intervalMin?: number
  prompt?: string
}

export interface AgentInfo {
  id: string
  name: string
  description?: string
  model: string
  modelId?: string
  fallbackModelId?: string
  channelIds?: string[]
  toolIds?: string[]
  skillIds?: string[]
  avatarColor?: string
  system?: boolean       // built-in system agent (cannot be deleted)
  status: string
  workspaceDir: string
  env?: Record<string, string>  // per-agent env vars for exec tool
  heartbeat?: HeartbeatConfig   // built-in heartbeat config
  toolPolicy?: ToolPolicy       // per-agent tool permission policy
}

export interface ProviderEntry {
  id: string
  name: string
  provider: string
  apiKey: string      // 脱敏显示
  baseUrl?: string
  embedModel?: string // 覆盖默认 embedding 模型（可选）
  status: string      // "ok" | "error" | "untested"
  modelCount: number
}

export interface ModelEntry {
  id: string
  name: string
  provider: string
  model: string
  providerId?: string  // 引用 ProviderEntry.id
  apiKey?: string      // 兼容旧配置
  baseUrl?: string
  isDefault: boolean
  status: string // "ok" | "error" | "untested"
  supportsTools?: boolean // false = 不支持工具调用（如 deepseek-reasoner）
  /** 绑定 provider 的测试状态（后端 join 附加） */
  providerStatus?: string // "ok" | "error" | "untested"
}

export interface ProbeModelInfo {
  id: string
  name: string
}

export interface AllowedUserInfo {
  id: number
  username?: string
  firstName?: string
}

export interface ChannelEntry {
  id: string
  name: string
  type: string
  config: Record<string, string>
  enabled: boolean
  status: string
  allowedFromUsers?: AllowedUserInfo[]
}

export interface ToolEntry {
  id: string
  name: string
  type: string
  apiKey: string
  baseUrl?: string
  enabled: boolean
  status: string
}

export interface SkillEntry {
  id: string
  name: string
  description: string
  version: string
  path: string
  enabled: boolean
}

export interface FileEntry {
  name: string
  isDir: boolean
  size: number
  modTime: string
}

export interface FileNode {
  name: string
  path: string
  isDir: boolean
  size: number
  modTime: string
  children?: FileNode[]
}

export interface CronJob {
  id: string
  name: string
  remark?: string
  enabled: boolean
  schedule: { kind: 'cron' | 'every' | 'at'; expr?: string; everyMs?: number; tz?: string }
  payload: { kind: string; message: string; model?: string }
  delivery: { mode: string }
  agentId?: string
  createdAtMs: number
  state?: {
    nextRunAtMs?: number
    lastRunAtMs?: number
    lastStatus?: string
  }
}

// ── API Calls ────────────────────────────────────────────────────────────

export const agents = {
  list: () => api.get<AgentInfo[]>('/agents'),
  get: (id: string) => api.get<AgentInfo>(`/agents/${id}`),
  create: (data: Partial<AgentInfo> & { id: string; name: string }) => api.post<AgentInfo>('/agents', data),
  update: (id: string, data: Partial<AgentInfo>) => api.patch<AgentInfo>(`/agents/${id}`, data),
  delete: (id: string) => api.delete(`/agents/${id}`),
  /** Agent 间通信：向目标 Agent 发消息，同步等待回复 */
  message: (targetId: string, message: string, fromAgentId?: string) =>
    api.post<{ response: string }>(`/agents/${targetId}/message`, { message, fromAgentId }),
  /** 获取成员的会话历史列表 */
  listSessions: (agentId: string, limit = 20) =>
    api.get<any[]>(`/sessions?agentId=${encodeURIComponent(agentId)}&limit=${limit}`),
}

export const providers = {
  list: () => api.get<{ providers: ProviderEntry[] }>('/providers'),
  create: (data: Partial<ProviderEntry>) => api.post<{ provider: ProviderEntry }>('/providers', data),
  update: (id: string, data: Partial<ProviderEntry>) => api.put<{ provider: ProviderEntry }>(`/providers/${id}`, data),
  delete: (id: string) => api.delete(`/providers/${id}`),
  test: (id: string) => api.post<{ status: string; message: string }>(`/providers/${id}/test`),
}

export const models = {
  list: () => api.get<ModelEntry[]>('/models'),
  create: (data: Partial<ModelEntry>) => api.post<ModelEntry>('/models', data),
  update: (id: string, data: Partial<ModelEntry>) => api.patch<ModelEntry>(`/models/${id}`, data),
  delete: (id: string) => api.delete(`/models/${id}`),
  test: (id: string) => api.post<{ valid: boolean; error?: string }>(`/models/${id}/test`),
  probe: (baseUrl: string, apiKey?: string, provider?: string, providerId?: string) =>
    api.get<{ models: ProbeModelInfo[]; count: number }>('/models/probe', {
      params: { baseUrl, apiKey: apiKey || undefined, provider: provider || undefined, providerId: providerId || undefined },
    }),
  envKeys: () =>
    api.get<{ envKeys: { provider: string; envVar: string; masked: string; baseUrl: string }[] }>('/models/env-keys'),
}

// Global channel registry (deprecated — kept for backward compat)
export const channels = {
  list: () => api.get<ChannelEntry[]>('/channels'),
  create: (data: Partial<ChannelEntry>) => api.post<ChannelEntry>('/channels', data),
  update: (id: string, data: Partial<ChannelEntry>) => api.patch<ChannelEntry>(`/channels/${id}`, data),
  delete: (id: string) => api.delete(`/channels/${id}`),
  test: (id: string) => api.post<{ valid: boolean }>(`/channels/${id}/test`),
}

export interface ChannelOverviewItem {
  agentId: string
  agentName: string
  avatarColor?: string
  channelId: string
  name: string
  type: string
  enabled: boolean
  status: string
  callbackUrl?: string
  config: Record<string, string>
}

export const channelsOverviewApi = {
  get: () => api.get<{
    baseUrl: string
    counts: Record<string, number>
    channels: ChannelOverviewItem[]
  }>('/channels/overview'),
}

// Per-agent channel config — each member manages its own bot tokens
export const agentChannels = {
  list: (agentId: string) => api.get<ChannelEntry[]>(`/agents/${agentId}/channels`),
  set: (agentId: string, channels: ChannelEntry[]) => api.put(`/agents/${agentId}/channels`, channels),
  test: (agentId: string, chId: string) => api.post<{ valid: boolean; botName?: string; error?: string }>(`/agents/${agentId}/channels/${chId}/test`),
  // Pending users
  checkToken: (agentId: string, token: string) => api.post<{ valid: boolean; botName?: string; duplicate?: boolean; usedBy?: string; usedByCh?: string; error?: string }>(`/agents/${agentId}/channels/check-token`, { token }),
  listPending: (agentId: string, chId: string) => api.get<PendingUser[]>(`/agents/${agentId}/channels/${chId}/pending`),
  allowUser: (agentId: string, chId: string, userId: number | string) => api.post(`/agents/${agentId}/channels/${chId}/pending/${userId}/allow`),
  dismissUser: (agentId: string, chId: string, userId: number | string) => api.delete(`/agents/${agentId}/channels/${chId}/pending/${userId}`),
  removeAllowed: (agentId: string, chId: string, userId: number | string) => api.delete(`/agents/${agentId}/channels/${chId}/allowed/${userId}`),
}

export interface PendingUser {
  id: number
  username?: string
  firstName?: string
  lastSeen: number
}

export const tools = {
  list: () => api.get<ToolEntry[]>('/tools'),
  create: (data: Partial<ToolEntry>) => api.post<ToolEntry>('/tools', data),
  update: (id: string, data: Partial<ToolEntry>) => api.patch<ToolEntry>(`/tools/${id}`, data),
  delete: (id: string) => api.delete(`/tools/${id}`),
  test: (id: string) => api.post<{ valid: boolean }>(`/tools/${id}/test`),
}

export const skills = {
  list: () => api.get<SkillEntry[]>('/skills'),
  install: (data: Partial<SkillEntry>) => api.post<SkillEntry>('/skills/install', data),
  delete: (id: string) => api.delete(`/skills/${id}`),
}

// Per-agent skill metadata (skill.json based, stored in agent workspace)
export interface AgentSkillMeta {
  id: string
  name: string
  version: string
  icon: string
  category: string
  description: string
  enabled: boolean
  installedAt: string
  source: string
}

export const agentSkills = {
  list: (agentId: string) => api.get<AgentSkillMeta[]>(`/agents/${agentId}/skills`),
  create: (agentId: string, data: { meta: Partial<AgentSkillMeta>; promptContent?: string }) =>
    api.post<AgentSkillMeta>(`/agents/${agentId}/skills`, data),
  update: (agentId: string, skillId: string, data: Partial<AgentSkillMeta>) =>
    api.patch<AgentSkillMeta>(`/agents/${agentId}/skills/${skillId}`, data),
  remove: (agentId: string, skillId: string) => api.delete(`/agents/${agentId}/skills/${skillId}`),
}

export const files = {
  read: (agentId: string, path: string) => api.get(`/agents/${agentId}/files/${path}`),
  readTree: (agentId: string) => api.get(`/agents/${agentId}/files/?tree=true`),
  write: (agentId: string, path: string, content: string) =>
    api.put(`/agents/${agentId}/files/${path}`, content, { headers: { 'Content-Type': 'text/plain' } }),
  delete: (agentId: string, path: string) => api.delete(`/agents/${agentId}/files/${path}`),
}

// Network (通讯录) — per-agent contact book
export interface ContactSummary {
  id: string
  source: string
  displayName: string
  tags?: string[]
  lastSeenAt: string
  msgCount: number
  primary: boolean
  isOwner?: boolean
  // E-01 (26.5.12v1): true if the backend cached an avatar image for this contact.
  hasAvatar?: boolean
}
export interface Contact extends ContactSummary {
  externalId: string
  body: string
  aliases?: string[]
  createdAt: string
  avatarPath?: string
}

// Chat profile (群档案) — sister type to Contact, lives in network/chats/.
// 26.4.24v1+ only.
export interface ChatSummary {
  id: string
  source: string
  title: string
  kind: string
  tags?: string[]
  memberCount?: number
  lastSeenAt: string
  msgCount: number
}
export interface Chat extends ChatSummary {
  externalId: string
  body: string
  createdAt: string
}

// F1 (26.5.16v1) — Feishu setup probe result shape.
export interface FeishuProbeResult {
  ok: boolean
  error?: 'auth_failed' | 'app_not_published' | 'missing_scopes' |
          'event_not_subscribed' | 'long_conn_disabled' | 'network' | 'unknown' | ''
  bot: {
    openId?: string
    name?: string
    avatarUrl?: string
  }
  published: boolean
  permissions: {
    granted: string[]
    missing: string[]
  }
  events: {
    subscribed: boolean
    longConnEnabled: boolean
  }
  joinedChats?: Array<{
    chatId: string
    name: string
    kind: string
    memberCount?: number
    ownerId?: string
  }>
}

// B-03 (26.5.12v1) — aggregated cross-agent views.
export interface ContactPerAgent {
  agentId: string
  agentName: string
  avatarColor?: string
  displayName: string
  tags?: string[]
  msgCount: number
  lastSeenAt: string
  isOwner?: boolean
  hasAvatar?: boolean
}
export interface AggregatedContact {
  id: string
  source: string
  displayName: string
  tags?: string[]
  totalMsgCount: number
  lastSeenAt: string
  perAgent: ContactPerAgent[]
}
export interface ChatPerAgent {
  agentId: string
  agentName: string
  avatarColor?: string
  title: string
  kind: string
  memberCount?: number
  tags?: string[]
  msgCount: number
  lastSeenAt: string
}
export interface AggregatedChat {
  id: string
  source: string
  title: string
  kind: string
  tags?: string[]
  totalMsgCount: number
  lastSeenAt: string
  perAgent: ChatPerAgent[]
}

export const networkApi = {
  list: (agentId: string) => api.get<{ contacts: ContactSummary[] }>(`/agents/${agentId}/network/contacts`),
  get: (agentId: string, contactId: string) =>
    api.get<Contact>(`/agents/${agentId}/network/contacts/${encodeURIComponent(contactId)}`),
  update: (agentId: string, contactId: string, patch: { displayName?: string; tags?: string[]; body?: string; isOwner?: boolean }) =>
    api.patch<Contact>(`/agents/${agentId}/network/contacts/${encodeURIComponent(contactId)}`, patch),
  delete: (agentId: string, contactId: string) =>
    api.delete(`/agents/${agentId}/network/contacts/${encodeURIComponent(contactId)}`),
  merge: (agentId: string, primaryId: string, aliasId: string) =>
    api.post(`/agents/${agentId}/network/contacts/${encodeURIComponent(primaryId)}/merge`, { aliasId }),
  refresh: (agentId: string) => api.post(`/agents/${agentId}/network/refresh`),

  // F1 (26.5.16v1) — Feishu setup wizard endpoints (not strictly under
  // networkApi, but kept here for proximity to channel-binding flows).
  // probe runs validation + bot info + scope check + event check + chat list
  // in a single call (8-12s budget).
  feishuProbe: (appId: string, appSecret: string) =>
    api.post<FeishuProbeResult>(`/feishu/probe`, { appId, appSecret }),
  feishuTestConnect: (appId: string, appSecret: string) =>
    api.post<{ ok: boolean; botName?: string; error?: string; latencyMs: number }>(
      `/feishu/test-connect`, { appId, appSecret }
    ),

  // E-01 (26.5.12v1) — avatar URL is built directly (no JSON wrap) so <img src>
  // can use it; uploadAvatar takes a Blob/File and POSTs raw bytes.
  avatarURL: (agentId: string, contactId: string) =>
    apiURL(`/agents/${agentId}/network/contacts/${encodeURIComponent(contactId)}/avatar`),
  uploadAvatar: (agentId: string, contactId: string, blob: Blob) =>
    api.post(`/agents/${agentId}/network/contacts/${encodeURIComponent(contactId)}/avatar`, blob, {
      headers: { 'Content-Type': blob.type || 'application/octet-stream' },
    }),
  deleteAvatar: (agentId: string, contactId: string) =>
    api.delete(`/agents/${agentId}/network/contacts/${encodeURIComponent(contactId)}/avatar`),

  // B-03 (26.5.12v1) — cross-agent aggregated views (admin-facing).
  listAllContacts: (params?: { source?: string; q?: string; tag?: string; limit?: number }) =>
    api.get<{ contacts: AggregatedContact[]; total: number }>(`/network/contacts`, { params }),
  listAllChats: (params?: { source?: string; q?: string; tag?: string; limit?: number }) =>
    api.get<{ chats: AggregatedChat[]; total: number }>(`/network/chats`, { params }),

  // Chat profile (26.4.24v1)
  listChats: (agentId: string) => api.get<{ chats: ChatSummary[] }>(`/agents/${agentId}/network/chats`),
  getChat: (agentId: string, chatId: string) =>
    api.get<Chat>(`/agents/${agentId}/network/chats/${encodeURIComponent(chatId)}`),
  updateChat: (agentId: string, chatId: string, patch: { title?: string; kind?: string; tags?: string[]; body?: string; memberCount?: number }) =>
    api.patch<Chat>(`/agents/${agentId}/network/chats/${encodeURIComponent(chatId)}`, patch),
  deleteChat: (agentId: string, chatId: string) =>
    api.delete(`/agents/${agentId}/network/chats/${encodeURIComponent(chatId)}`),
}

export const config = {
  get: () => api.get('/config'),
  patch: (data: any) => api.patch('/config', data),
  testKey: (provider: string, key: string) => api.post('/config/test-key', { provider, key }),
}

export const memoryApi = {
  tree: (agentId: string) => api.get(`/agents/${agentId}/memory/tree`),
  readFile: (agentId: string, path: string) => api.get(`/agents/${agentId}/memory/file/${path}`),
  writeFile: (agentId: string, path: string, content: string) =>
    api.put(`/agents/${agentId}/memory/file/${path}`, content, { headers: { 'Content-Type': 'text/plain' } }),
  dailyLog: (agentId: string, content: string) =>
    api.post(`/agents/${agentId}/memory/daily`, content, { headers: { 'Content-Type': 'text/plain' } }),
}

export const cron = {
  /** List all jobs. Pass agentId to filter by owner; '__global__' for jobs with no owner. */
  list: (agentId?: string) => api.get<CronJob[]>('/cron', { params: agentId ? { agentId } : undefined }),
  create: (job: Partial<CronJob>) => api.post<CronJob>('/cron', job),
  update: (jobId: string, job: Partial<CronJob>) => api.patch<CronJob>(`/cron/${jobId}`, job),
  delete: (jobId: string) => api.delete(`/cron/${jobId}`),
  run: (jobId: string) => api.post(`/cron/${jobId}/run`),
  runs: (jobId: string) => api.get(`/cron/${jobId}/runs`),
}

// ChatParams are optional extra parameters passed through to the model.
export interface ChatParams {
  sessionId?: string // resume existing session; if set, server loads history, no need to send history[]
  context?: string   // extra system context (scenario background, page state)
  scenario?: string  // label e.g. "agent-creation", "general"
  skillId?: string   // skill-studio: restrict tools to this skill directory (sandbox)
  images?: string[]  // base64 data URIs
  history?: { role: 'user' | 'assistant'; content: string }[]  // prior turns for multi-turn context
}

// SSE chat helper
export function chatSSE(agentId: string, message: string, onEvent: (ev: any) => void, params?: ChatParams): AbortController {
  const ctrl = new AbortController()
  const token = localStorage.getItem('aipanel_token')

  fetch(apiURL(`/agents/${agentId}/chat`), {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: `Bearer ${token}` } : {})
    },
    body: JSON.stringify({ message, ...params }),
    signal: ctrl.signal
  }).then(async res => {
    if (!res.ok) {
      const text = await res.text()
      try {
        const err = JSON.parse(text)
        onEvent({ type: 'error', error: err.error || `HTTP ${res.status}` })
      } catch {
        onEvent({ type: 'error', error: `HTTP ${res.status}: ${text}` })
      }
      return
    }
    const reader = res.body?.getReader()
    if (!reader) return
    const decoder = new TextDecoder()
    let buffer = ''
    while (true) {
      const { done, value } = await reader.read()
      if (done) {
        onEvent({ type: 'done' })
        break
      }
      buffer += decoder.decode(value, { stream: true })
      const parts = buffer.split('\n')
      buffer = parts.pop() || ''
      for (const line of parts) {
        const trimmed = line.trim()
        if (trimmed.startsWith('data: ')) {
          try {
            const data = JSON.parse(trimmed.slice(6))
            onEvent(data)
            if (data.type === 'done' || data.type === 'error' || data.type === 'cancelled') return
          } catch {}
        }
      }
    }
  }).catch((err) => {
    if (err.name !== 'AbortError') {
      onEvent({ type: 'error', error: err.message || 'Network error' })
    }
  })
  return ctrl
}

// Stop an active generation on the server immediately (real-time harness cancellation).
export async function stopChat(agentId: string, sessionId: string): Promise<{ ok: boolean; stopped: boolean }> {
  const res = await api.post<{ ok: boolean; stopped: boolean }>(`/agents/${encodeURIComponent(agentId)}/chat/stop`, { sessionId })
  return res.data
}

// Manually compact older messages in a session (like /compact in mainstream harnesses).
export async function compactSession(agentId: string, sessionId: string): Promise<{
  ok: boolean
  compacted: boolean
  tokensBefore: number
  tokensAfter: number
}> {
  const res = await api.post(`/agents/${encodeURIComponent(agentId)}/sessions/${encodeURIComponent(sessionId)}/compact`)
  return res.data
}

// Resume an existing generation by subscribing to the session's broadcaster.
// Returns buffered events first (replay), then live events.
// If the worker no longer exists, receives {type:"idle"} immediately.
export function resumeSSE(agentId: string, sessionId: string, onEvent: (ev: any) => void): AbortController {
  const ctrl = new AbortController()
  const token = localStorage.getItem('aipanel_token')

  fetch(apiURL(`/agents/${agentId}/chat/stream?sessionId=${encodeURIComponent(sessionId)}`), {
    method: 'GET',
    headers: {
      ...(token ? { Authorization: `Bearer ${token}` } : {})
    },
    signal: ctrl.signal
  }).then(async res => {
    if (!res.ok) {
      onEvent({ type: 'idle' })
      return
    }
    const reader = res.body?.getReader()
    if (!reader) { onEvent({ type: 'idle' }); return }
    const decoder = new TextDecoder()
    let buffer = ''
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      const parts = buffer.split('\n')
      buffer = parts.pop() || ''
      for (const line of parts) {
        const trimmed = line.trim()
        if (trimmed.startsWith('data: ')) {
          try {
            const data = JSON.parse(trimmed.slice(6))
            onEvent(data)
            if (data.type === 'done' || data.type === 'error' || data.type === 'cancelled' || data.type === 'idle') return
          } catch {}
        }
      }
    }
  }).catch((err) => {
    if (err.name !== 'AbortError') {
      onEvent({ type: 'idle' })
    }
  })
  return ctrl
}

// Check if a session has an active background worker.
export async function getSessionStatus(agentId: string, sessionId: string): Promise<{status: 'idle'|'generating', hasWorker: boolean, bufferedEvents: number}> {
  const token = localStorage.getItem('aipanel_token')
  try {
    const res = await fetch(apiURL(`/agents/${agentId}/chat/status?sessionId=${encodeURIComponent(sessionId)}`), {
      headers: token ? { Authorization: `Bearer ${token}` } : {}
    })
    if (res.ok) return await res.json()
  } catch {}
  return { status: 'idle', hasWorker: false, bufferedEvents: 0 }
}

// ── Session types ────────────────────────────────────────────────────────

export interface SessionSummary {
  id: string
  agentId: string
  agentName: string
  filePath: string
  createdAt: number
  title?: string
  messageCount: number
  lastAt: number
  tokenEstimate: number
  /** 来源渠道："web" | "telegram" | "feishu" | "whatsapp"；空=面板 */
  source?: string
}

export interface SavedToolCall {
  id: string
  name: string
  input?: string
  result?: string
}

export interface ParsedMessage {
  role: 'user' | 'assistant' | 'compaction'
  text: string
  timestamp: number
  isCompact?: boolean
  toolCalls?: SavedToolCall[]
}

export interface SessionDetail {
  session: SessionSummary
  messages: ParsedMessage[]
  agent: { id: string; name: string }
}

// ── Sessions API ─────────────────────────────────────────────────────────

export const sessions = {
  list: (params?: { agentId?: string; limit?: number }) =>
    api.get<{ sessions: SessionSummary[]; total: number }>('/sessions', { params }),
  get: (agentId: string, sid: string) =>
    api.get<SessionDetail>(`/agents/${agentId}/sessions/${sid}`),
  delete: (agentId: string, sid: string) =>
    api.delete(`/sessions/${agentId}/${sid}`),
  rename: (agentId: string, sid: string, title: string) =>
    api.patch(`/sessions/${agentId}/${sid}`, { title }),
}

// ── Stats API ─────────────────────────────────────────────────────────────

export interface StatsResult {
  agents: { total: number; running: number }
  sessions: { total: number; totalMessages: number; totalTokens: number }
  topAgents: { id: string; name: string; sessions: number; messages: number; tokens: number }[]
}

export const statsApi = {
  get: () => api.get<StatsResult>('/stats'),
}

// ── Logs API ──────────────────────────────────────────────────────────────

export const logsApi = {
  get: (limit = 200) => api.get<{ lines: string[] }>('/logs', { params: { limit } }),
}

// ── Relations API ─────────────────────────────────────────────────────────

export interface RelationRow {
  agentId: string
  agentName: string
  relationType: string
  strength: string
  desc: string
}

export interface RelationsResponse {
  content: string
  parsed: RelationRow[]
}

export interface TeamGraphNode {
  id: string
  name: string
  status: string
  avatarColor?: string
}

export interface TeamGraphEdge {
  from: string
  to: string
  type: string
  strength: string
  label: string
}

export interface TeamGraph {
  nodes: TeamGraphNode[]
  edges: TeamGraphEdge[]
}

export const relationsApi = {
  get: (agentId: string) => api.get<RelationsResponse>(`/agents/${agentId}/relations`),
  put: (agentId: string, content: string) =>
    api.put(`/agents/${agentId}/relations`, content, { headers: { 'Content-Type': 'text/plain' } }),
  graph: () => api.get<TeamGraph>('/team/graph'),
  clearAll: () => api.delete('/team/relations'),
  putEdge: (from: string, to: string, type: string, strength: string, desc: string) =>
    api.put('/team/relations/edge', { from, to, type, strength, desc }),
  deleteEdge: (from: string, to: string) =>
    api.delete(`/team/relations/edge?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`),
}

export interface MemConfig {
  enabled: boolean
  schedule: 'hourly' | 'every6h' | 'daily' | 'weekly'
  keepTurns: number
  focusHint: string
  cronJobId: string
}

export interface MemRunLog {
  timestamp: number // unix ms
  status: 'ok' | 'error'
  message: string
}

export const memoryConfigApi = {
  getConfig: (agentId: string) => api.get<MemConfig>(`/agents/${agentId}/memory/config`),
  setConfig: (agentId: string, cfg: Partial<MemConfig>) =>
    api.put<MemConfig>(`/agents/${agentId}/memory/config`, cfg),
  consolidate: (agentId: string) =>
    api.post<{ ok: boolean; message: string }>(`/agents/${agentId}/memory/consolidate`),
  runLog: (agentId: string) =>
    api.get<MemRunLog[]>(`/agents/${agentId}/memory/run-log`),
}

// ── Conversation Log API ──────────────────────────────────────────────────

export interface ConvEntry {
  ts: string
  role: 'user' | 'assistant'
  content: string
  channelId: string
  channelType: string
  sender?: string
}

export interface ChannelSummary {
  channelId: string
  channelType: string
  messageCount: number
  lastAt: string
  firstAt: string
}

export interface GlobalConvRow {
  agentId: string
  agentName: string
  channelId: string
  channelType: string
  messageCount: number
  lastAt: string
  firstAt: string
}

export const agentConversations = {
  list: (agentId: string) =>
    api.get<ChannelSummary[]>(`/agents/${agentId}/conversations`),
  messages: (agentId: string, channelId: string, params?: { limit?: number; offset?: number }) =>
    api.get<{ total: number; messages: ConvEntry[] }>(
      `/agents/${agentId}/conversations/${channelId}`,
      { params }
    ),
  globalList: (params?: { agentId?: string; channelType?: string }) =>
    api.get<GlobalConvRow[]>('/conversations', { params }),
}

// ─── Projects ────────────────────────────────────────────────────────────────

export interface ProjectInfo {
  id: string
  name: string
  description?: string
  tags?: string[]
  editors: string[]   // empty = all agents can write; ['__none__'] = read-only for all
  createdAt: string
  updatedAt: string
}

export const projects = {
  list: () => api.get<ProjectInfo[]>('/projects'),
  get: (id: string) => api.get<ProjectInfo>(`/projects/${id}`),
  create: (data: { id: string; name: string; description?: string; tags?: string[] }) =>
    api.post<ProjectInfo>('/projects', data),
  update: (id: string, data: { name?: string; description?: string; tags?: string[] }) =>
    api.patch<ProjectInfo>(`/projects/${id}`, data),
  delete: (id: string) => api.delete(`/projects/${id}`),
  // Permissions
  setPermissions: (id: string, editors: string[]) =>
    api.put<ProjectInfo>(`/projects/${id}/permissions`, { editors }),
  // File management
  readTree: (id: string, path = '/') => api.get(`/projects/${id}/files${path}?tree=true`),
  readFile: (id: string, path: string) => api.get(`/projects/${id}/files/${path}`),
  writeFile: (id: string, path: string, content: string) =>
    api.put(`/projects/${id}/files/${path}`, content, { headers: { 'Content-Type': 'text/plain; charset=utf-8' } }),
  deleteFile: (id: string, path: string) => api.delete(`/projects/${id}/files/${path}`),
}

// ─── Background Tasks (Subagents) ────────────────────────────────────────────

export interface TaskInfo {
  id: string
  agentId: string
  label?: string
  task: string
  status: 'pending' | 'running' | 'done' | 'error' | 'killed'
  output: string
  error?: string
  sessionId: string
  spawnedBy?: string
  spawnedBySession?: string
  model?: string
  taskType?: 'task' | 'report' | 'system'  // task delegation | report | internal
  relation?: string                          // relation type at spawn time
  createdAt: number
  startedAt?: number
  endedAt?: number
  duration?: string
}

export interface EligibleTarget {
  agentId: string
  relation: string  // "上下级" | "平级协作"
  mode: string      // "task" | "report"
}

export const tasks = {
  list: (params?: { agentId?: string; status?: string; sessionId?: string }) =>
    api.get<TaskInfo[]>('/tasks', { params }),
  get: (id: string) => api.get<TaskInfo>(`/tasks/${id}`),
  spawn: (data: {
    agentId: string
    task: string
    label?: string
    model?: string
    spawnedBy?: string
    taskType?: string
  }) => api.post<TaskInfo>('/tasks', data),
  kill: (id: string) => api.delete(`/tasks/${id}`),
  eligibleTargets: (from: string, mode: 'task' | 'report') =>
    api.get<EligibleTarget[]>('/tasks/eligible', { params: { from, mode } }),
}

// ── Goals & Planning ──────────────────────────────────────────────────────────

export interface Milestone {
  id: string
  title: string
  dueAt: string  // ISO 8601
  done: boolean
  agentIds?: string[]
}

export interface GoalCheck {
  id: string
  goalId: string
  name: string
  schedule: string
  tz?: string
  agentId: string
  prompt: string
  cronJobId: string
  enabled: boolean
  createdAt: string
}

export interface CheckRecord {
  id: string
  goalId: string
  checkId: string
  agentId: string
  runAt: string
  output: string
  status: 'ok' | 'error'
}

export interface GoalInfo {
  id: string
  title: string
  description?: string
  type: 'personal' | 'team'
  agentIds: string[]
  status: 'draft' | 'active' | 'completed' | 'cancelled'
  progress: number
  startAt: string
  endAt: string
  startCronId?: string
  endCronId?: string
  milestones: Milestone[]
  checks: GoalCheck[]
  createdAt: string
  updatedAt: string
}

export const goalsApi = {
  list: (agentId?: string) =>
    api.get<GoalInfo[]>('/goals', { params: agentId ? { agentId } : undefined }),
  create: (data: Partial<GoalInfo>) => api.post<GoalInfo>('/goals', data),
  get: (id: string) => api.get<GoalInfo>(`/goals/${id}`),
  update: (id: string, data: Partial<GoalInfo>) => api.patch(`/goals/${id}`, data),
  delete: (id: string) => api.delete(`/goals/${id}`),
  updateProgress: (id: string, progress: number) =>
    api.patch(`/goals/${id}/progress`, { progress }),
  setMilestoneDone: (goalId: string, milestoneId: string, done: boolean) =>
    api.patch(`/goals/${goalId}/milestones/${milestoneId}`, { done }),
  // Checks
  listChecks: (goalId: string) => api.get<GoalCheck[]>(`/goals/${goalId}/checks`),
  addCheck: (goalId: string, data: Partial<GoalCheck>) =>
    api.post<GoalCheck>(`/goals/${goalId}/checks`, data),
  updateCheck: (goalId: string, checkId: string, data: Partial<GoalCheck>) =>
    api.patch(`/goals/${goalId}/checks/${checkId}`, data),
  removeCheck: (goalId: string, checkId: string) =>
    api.delete(`/goals/${goalId}/checks/${checkId}`),
  runCheck: (goalId: string, checkId: string) =>
    api.post(`/goals/${goalId}/checks/${checkId}/run`),
  listCheckRecords: (goalId: string) =>
    api.get<CheckRecord[]>(`/goals/${goalId}/check-records`),
}

// ── Subagent Events (Dispatch Panel) ─────────────────────────────────────────

export interface SubagentEvent {
  type: 'spawn' | 'report' | 'done' | 'error'
  subagentSessionId: string
  agentId: string
  agentName: string
  avatarColor: string
  content?: string
  status?: string
  progress?: number
  timestamp: number
}

/**
 * GET /api/subagent-events?sessionId=xxx
 * Returns stored subagent lifecycle events for a parent session.
 * Used by DispatchPanel to restore state after a page reload.
 */
export const getSubagentEvents = (sessionId: string) =>
  api.get<SubagentEvent[]>('/subagent-events', { params: { sessionId } })

// ── Update ────────────────────────────────────────────────────────────────────

export interface UpdateCheckResult {
  current: string
  latest: string
  hasUpdate: boolean
  releaseUrl: string
}

export interface UpdateStatus {
  stage: 'idle' | 'downloading' | 'verifying' | 'applying' | 'done' | 'failed' | 'rolledback'
  progress: number   // 0-100
  message: string
  oldVersion: string
  newVersion: string
  updatedAt: string
}

export const updateApi = {
  check: () => api.get<UpdateCheckResult>('/update/check'),
  apply: (version?: string) => api.post('/update/apply', version ? { version } : {}),
  // status 是 public endpoint，无需 auth token（服务重启后前端仍可轮询）
  status: () => axios.get<UpdateStatus>(apiURL('/update/status')),
}

export const usageApi = {
  summary: (params: Record<string, any>) => api.get('/usage/summary', { params }),
  timeline: (params: Record<string, any>) => api.get('/usage/timeline', { params }),
  records: (params: Record<string, any>) => api.get('/usage/records', { params }),
}

// ── Durable Runs & OTel Trace (Phase 4) ──────────────────────────────────────

export interface DurableRun {
  id: string
  agentId: string
  sessionId?: string
  source: string
  provider?: string
  model?: string
  prompt: string
  status: 'queued' | 'running' | 'waiting_approval' | 'succeeded' | 'failed' | 'interrupted' | 'cancelled'
  inputTokens: number
  outputTokens: number
  cacheReadTokens: number
  cacheWriteTokens: number
  costUsd: number
  error?: string
  startedAt: number
  finishedAt: number
  durationMs: number
}

export interface RunStep {
  id: string
  runId: string
  seq: number
  kind: 'model' | 'tool' | 'approval' | 'compaction' | string
  name: string
  status: string
  inputPreview?: string
  outputPreview?: string
  inputTokens?: number
  outputTokens?: number
  cacheReadTokens?: number
  error?: string
  startedAt: number
  finishedAt: number
  durationMs: number
}

export interface RunCheckpoint {
  runId: string
  stepSeq: number
  stateJson: string
  updatedAt: number
}

export interface RunDetail {
  run: DurableRun
  steps: RunStep[]
  checkpoint?: RunCheckpoint
}

export interface RunSummaryStats {
  totalRuns: number
  succeeded: number
  failed: number
  interrupted: number
  running: number
  totalCostUsd: number
  totalInputTokens: number
  totalOutputTokens: number
  totalCacheReadTokens: number
  cacheHitRate: number
  avgDurationMs: number
}

export interface OTelSpan {
  traceId: string
  spanId: string
  parentSpanId?: string
  name: string
  kind: string
  startTimeUnixNano: number
  endTimeUnixNano: number
  status: string
  attributes?: Record<string, any>
}

export const runsApi = {
  list: (params?: { agentId?: string; sessionId?: string; status?: string; limit?: number }) =>
    api.get<{ runs: DurableRun[]; stats: RunSummaryStats }>('/runs', { params }),
  get: (id: string) => api.get<RunDetail>(`/runs/${encodeURIComponent(id)}`),
  trace: (id: string) => api.get<{ runId: string; traceId: string; spans: OTelSpan[] }>(`/runs/${encodeURIComponent(id)}/trace`),
  retry: (id: string) => api.post<{ ok: boolean; taskId: string; agentId: string; retriedFrom: string }>(`/runs/${encodeURIComponent(id)}/retry`),
}

// ── Enterprise Zero-Code HTTP Business Connectors ──────────────────────────────

export interface EnterpriseConnectorParam {
  name: string
  type: string
  description: string
  required?: boolean
  default?: string
}

export interface EnterpriseConnector {
  id: string
  name: string
  description: string
  category?: string
  method: string
  url: string
  headers?: Record<string, string>
  params?: EnterpriseConnectorParam[]
  bodyTemplate?: string
  allowPrivateNetwork?: boolean
  readOnly?: boolean
  timeoutSec?: number
  enabled: boolean
  status?: string
  toolName?: string
}

export const connectorsApi = {
  list: () => api.get<{ connectors: EnterpriseConnector[] }>('/connectors'),
  create: (data: Partial<EnterpriseConnector>) =>
    api.post<{ connector: EnterpriseConnector }>('/connectors', data),
  update: (id: string, data: Partial<EnterpriseConnector>) =>
    api.patch<{ connector: EnterpriseConnector }>(`/connectors/${encodeURIComponent(id)}`, data),
  delete: (id: string) => api.delete(`/connectors/${encodeURIComponent(id)}`),
  test: (id: string, params: Record<string, any> = {}) =>
    api.post<{ status: string; latencyMs: number; output: string; error?: string }>(
      `/connectors/${encodeURIComponent(id)}/test`,
      { params }
    ),
}

export default api
