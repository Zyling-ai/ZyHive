<template>
  <div class="tools-page">
    <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px">
      <h2 style="margin: 0"><el-icon style="vertical-align:-2px;margin-right:6px"><SetUp /></el-icon>能力配置 <span style="font-size:12px;color:#64748b;font-weight:400;">（全局，所有成员共享）</span></h2>
      <el-button type="primary" @click="openAdd">
        <el-icon><Plus /></el-icon> 添加能力
      </el-button>
    </div>
    <p style="margin: 0 0 16px; color: #64748b; font-size: 13px;">
      配置<strong>所有 AI 成员</strong>都能使用的工具 API Key，例如 Brave Search、ElevenLabs 等。<br>
      如需配置<strong>某个成员专属</strong>的 API Key 或 Token，请进入该成员的「环境变量」Tab。
    </p>

    <el-card shadow="hover">
      <el-table :data="list" stripe>
        <el-table-column prop="name" label="名称" min-width="160" />
        <el-table-column label="类型" width="140">
          <template #default="{ row }">
            <el-tag size="small">{{ row.type }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="API Key" min-width="180">
          <template #default="{ row }">
            <code style="font-size: 12px; color: #909399">{{ row.apiKey }}</code>
          </template>
        </el-table-column>
        <el-table-column label="启用" width="80">
          <template #default="{ row }">
            <el-switch v-model="row.enabled" @change="toggleEnabled(row)" size="small" />
          </template>
        </el-table-column>
        <el-table-column label="状态" width="80">
          <template #default="{ row }">
            <el-tag :type="row.status === 'ok' ? 'success' : 'info'" size="small">
              {{ row.status === 'ok' ? '✓' : '?' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="180">
          <template #default="{ row }">
            <el-button size="small" @click="testTool(row)">测试</el-button>
            <el-button size="small" @click="openEdit(row)">编辑</el-button>
            <el-button size="small" type="danger" @click="deleteTool(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="dialogVisible" :title="editingId ? '编辑能力' : '添加能力'" width="520px">
      <el-form :model="form" label-width="100px">
        <el-form-item label="类型" required>
          <el-select v-model="form.type" style="width: 100%">
            <el-option label="Brave Search" value="brave_search" />
            <el-option label="ElevenLabs" value="elevenlabs" />
            <el-option label="自定义" value="custom" />
          </el-select>
        </el-form-item>
        <el-form-item label="名称" required>
          <el-input v-model="form.name" placeholder="如 Brave Search" />
        </el-form-item>
        <el-form-item label="ID">
          <el-input v-model="form.id" placeholder="唯一标识" />
        </el-form-item>
        <el-form-item label="API Key" required>
          <el-input v-model="form.apiKey" type="password" show-password />
        </el-form-item>
        <el-form-item v-if="form.type === 'custom'" label="Base URL">
          <el-input v-model="form.baseUrl" placeholder="https://..." />
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="form.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" @click="saveTool" :loading="saving">保存</el-button>
      </template>
    </el-dialog>

    <!-- ── 全局工具权限策略 ── -->
    <el-card shadow="hover" style="margin-top: 28px;">
      <template #header>
        <span style="font-weight: 600; font-size: 14px;">🔒 全局工具权限策略</span>
        <span style="font-size: 12px; color: #64748b; margin-left: 8px;">这是所有成员的权限上限，成员策略只能进一步收紧</span>
      </template>

      <el-form label-width="96px" size="default" style="max-width: 720px;">
        <el-form-item label="岗位预设">
          <div style="display:flex;gap:8px;flex-wrap:wrap">
            <el-button size="small" plain @click="applyGlobalPreset('readonly')">🛡️ 只读咨询岗</el-button>
            <el-button size="small" plain @click="applyGlobalPreset('office')">💼 办公文秘岗</el-button>
            <el-button size="small" plain @click="applyGlobalPreset('business')">🏢 业务集成岗（含 ERP/CRM）</el-button>
            <el-button size="small" plain @click="applyGlobalPreset('coding')">💻 研发运维岗</el-button>
          </div>
        </el-form-item>

        <el-form-item label="Profile">
          <el-select v-model="globalPolicy.profile" placeholder="不限制（full）" style="width: 320px;" clearable>
            <el-option label="full — 全量能力（默认不限制）" value="full" />
            <el-option label="readonly — 只读咨询（仅读文件/知识库/记忆，零写入）" value="readonly" />
            <el-option label="office — 办公文秘（读写文档+项目+联网+发送文件，禁命令）" value="office" />
            <el-option label="business — 业务集成（办公+企业 biz__* 接口+MCP，禁命令）" value="business" />
            <el-option label="coding — 研发运维（文件+命令+Agent+记忆）" value="coding" />
            <el-option label="messaging — 仅消息+会话" value="messaging" />
            <el-option label="minimal — 仅发送消息+记忆" value="minimal" />
          </el-select>
        </el-form-item>

        <el-form-item label="全局 Allow">
          <div style="width: 100%">
            <el-tag
              v-for="(item, idx) in globalPolicy.allow"
              :key="idx"
              closable
              size="small"
              style="margin: 2px 4px 2px 0;"
              @close="globalPolicy.allow.splice(idx, 1)"
            >{{ item }}</el-tag>
            <el-input
              v-model="globalPolicyAllowInput"
              size="small"
              placeholder="工具名或 group:xx，回车添加"
              style="width: 260px; margin-top: 4px;"
              @keyup.enter="addGlobalTag('allow')"
            >
              <template #append><el-button @click="addGlobalTag('allow')">添加</el-button></template>
            </el-input>
          </div>
        </el-form-item>

        <el-form-item label="全局 Deny">
          <div style="width: 100%">
            <el-tag
              v-for="(item, idx) in globalPolicy.deny"
              :key="idx"
              closable
              type="danger"
              size="small"
              style="margin: 2px 4px 2px 0;"
              @close="globalPolicy.deny.splice(idx, 1)"
            >{{ item }}</el-tag>
            <el-input
              v-model="globalPolicyDenyInput"
              size="small"
              placeholder="工具名或 group:xx，回车拒绝"
              style="width: 260px; margin-top: 4px;"
              @keyup.enter="addGlobalTag('deny')"
            >
              <template #append><el-button @click="addGlobalTag('deny')">添加</el-button></template>
            </el-input>
          </div>
        </el-form-item>

        <el-form-item label="全局 Ask">
          <div style="width: 100%">
            <el-tag
              v-for="(item, idx) in globalPolicy.ask"
              :key="idx"
              closable
              type="warning"
              size="small"
              style="margin: 2px 4px 2px 0;"
              @close="globalPolicy.ask.splice(idx, 1)"
            >🛡 {{ item }}</el-tag>
            <el-input
              v-model="globalPolicyAskInput"
              size="small"
              placeholder="工具名或 group:xx，回车设为需审批"
              style="width: 260px; margin-top: 4px;"
              @keyup.enter="addGlobalTag('ask')"
            >
              <template #append><el-button @click="addGlobalTag('ask')">添加</el-button></template>
            </el-input>
          </div>
        </el-form-item>

        <el-form-item label="">
          <el-button type="primary" :loading="globalPolicySaving" @click="saveGlobalPolicy">
            保存全局策略
          </el-button>
          <el-button plain @click="loadGlobalPolicy">重置</el-button>
          <span v-if="globalPolicySaved" style="margin-left:10px;color:#67c23a;font-size:13px;">✓ 已保存</span>
        </el-form-item>
      </el-form>
    </el-card>

    <!-- ── MCP 工具服务器 & 对外 MCP 端点 ── -->
    <el-card shadow="hover" style="margin-top: 24px;">
      <template #header>
        <div style="display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:8px;">
          <div>
            <span style="font-weight: 600; font-size: 14px;">🔌 MCP 工具生态（Model Context Protocol）</span>
            <span style="font-size: 12px; color: #64748b; margin-left: 8px;">接入外部 stdio / Streamable HTTP MCP 服务器，全部工具自动纳入策略与审批治理（可用 <code>group:mcp</code> 控制）</span>
          </div>
          <el-button type="primary" size="small" @click="openAddMCP">+ 添加 MCP 服务器</el-button>
        </div>
      </template>

      <el-alert type="info" :closable="false" style="margin-bottom: 14px;">
        <template #title>
          <span style="font-size: 12px;">
            ZyHive 同时内置标准 <strong>MCP Server</strong>：外部工具（Claude Code / Cursor / Antigravity）可通过
            <code>POST {{ zyhiveMCPEndpoint }}</code>（Header: <code>Authorization: Bearer &lt;token&gt;</code>）直接列举成员、派遣任务与处理审批。
          </span>
        </template>
      </el-alert>

      <el-table :data="mcpServers" size="small" style="width:100%;" empty-text="暂未接入外部 MCP 服务器，点击右上角添加">
        <el-table-column prop="name" label="名称" min-width="120" />
        <el-table-column prop="transport" label="传输方式" width="90">
          <template #default="{ row }">
            <el-tag size="small" type="info">{{ row.transport }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="目标" min-width="200">
          <template #default="{ row }">
            <code style="font-size:12px;">{{ row.transport === 'stdio' ? [row.command, ...(row.args || [])].join(' ') : row.url }}</code>
          </template>
        </el-table-column>
        <el-table-column label="工具数" width="80">
          <template #default="{ row }">{{ row.toolCount || 0 }}</template>
        </el-table-column>
        <el-table-column label="状态" width="95">
          <template #default="{ row }">
            <el-tag :type="!row.enabled ? 'info' : row.status === 'ok' ? 'success' : row.status === 'error' ? 'danger' : 'warning'" size="small">
              {{ !row.enabled ? '已禁用' : row.status || 'untested' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="160" fixed="right">
          <template #default="{ row }">
            <el-button size="small" link @click="testMCP(row)">探测工具</el-button>
            <el-button size="small" link @click="openEditMCP(row)">编辑</el-button>
            <el-button size="small" link type="danger" @click="deleteMCP(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="mcpDialogVisible" :title="editingMCPId ? '编辑 MCP 服务器' : '添加 MCP 服务器'" width="540px">
      <el-form :model="mcpForm" label-width="105px" size="default">
        <el-form-item label="名称" required>
          <el-input v-model="mcpForm.name" placeholder="如 GitHub / Notion / Filesystem" />
        </el-form-item>
        <el-form-item label="传输协议">
          <el-radio-group v-model="mcpForm.transport">
            <el-radio value="http">Streamable HTTP</el-radio>
            <el-radio value="stdio">本地 stdio 命令</el-radio>
          </el-radio-group>
        </el-form-item>
        <template v-if="mcpForm.transport === 'http'">
          <el-form-item label="服务 URL" required>
            <el-input v-model="mcpForm.url" placeholder="https://mcp.example.com/mcp" style="font-family:monospace;" />
          </el-form-item>
          <el-form-item label="允许本机地址">
            <el-switch v-model="mcpForm.allowLocalhost" />
            <span style="font-size:12px;color:#64748b;margin-left:8px;">仅本地回环 MCP 服务需开启</span>
          </el-form-item>
          <el-form-item label="自定义请求头">
            <el-input v-model="mcpHeadersStr" type="textarea" :rows="2" placeholder="每行一条 Header: Value（如 Authorization: Bearer ...）" style="font-family:monospace;font-size:12px;" />
          </el-form-item>
        </template>
        <template v-else>
          <el-form-item label="可执行命令" required>
            <el-input v-model="mcpForm.command" placeholder="如 npx 或 uvx" style="font-family:monospace;" />
          </el-form-item>
          <el-form-item label="命令参数">
            <el-input v-model="mcpArgsStr" placeholder="如 -y @modelcontextprotocol/server-github" style="font-family:monospace;" />
          </el-form-item>
          <el-form-item label="隔离环境变量">
            <el-input v-model="mcpEnvStr" type="textarea" :rows="2" placeholder="每行一个 KEY=VALUE（默认不继承宿主密钥）" style="font-family:monospace;font-size:12px;" />
          </el-form-item>
        </template>
        <el-form-item label="启用">
          <el-switch v-model="mcpForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="mcpDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="mcpSaving" @click="saveMCP">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import api, { tools as toolsApi, config as configApi, type ToolEntry } from '../api'
import { apiURL } from '../api/base'

const list = ref<ToolEntry[]>([])
const dialogVisible = ref(false)
const editingId = ref('')
const saving = ref(false)

const form = reactive({
  id: '', name: '', type: 'brave_search', apiKey: '', baseUrl: '', enabled: true,
})

async function loadList() {
  try {
    const res = await toolsApi.list()
    list.value = res.data
  } catch (e: any) {
    ElMessage.error('加载能力列表失败: ' + (e?.response?.data?.error || e?.message || '未知错误'))
  }
}

function openAdd() {
  editingId.value = ''
  Object.assign(form, { id: '', name: '', type: 'brave_search', apiKey: '', baseUrl: '', enabled: true })
  dialogVisible.value = true
}

function openEdit(row: ToolEntry) {
  editingId.value = row.id
  Object.assign(form, { ...row })
  dialogVisible.value = true
}

async function saveTool() {
  if (!form.name || !form.type) {
    ElMessage.warning('请填写必要字段')
    return
  }
  if (!form.id) {
    form.id = form.type + '-' + Date.now().toString(36)
  }
  saving.value = true
  try {
    if (editingId.value) {
      await toolsApi.update(editingId.value, { ...form } as any)
    } else {
      await toolsApi.create({ ...form, status: 'untested' } as any)
    }
    ElMessage.success('保存成功')
    dialogVisible.value = false
    loadList()
  } catch (e: any) {
    ElMessage.error(e.response?.data?.error || '保存失败')
  } finally {
    saving.value = false
  }
}

async function toggleEnabled(row: ToolEntry) {
  try {
    await toolsApi.update(row.id, { enabled: row.enabled } as any)
  } catch {
    ElMessage.error('更新失败')
  }
}

async function testTool(row: ToolEntry) {
  try {
    await toolsApi.test(row.id)
    ElMessage.success('测试成功')
    loadList()
  } catch {
    ElMessage.error('测试失败')
  }
}

async function deleteTool(row: ToolEntry) {
  try {
    await ElMessageBox.confirm(`确定删除 "${row.name}"？`, '确认删除', { type: 'warning' })
    await toolsApi.delete(row.id)
    ElMessage.success('已删除')
    loadList()
  } catch {}
}

// ── 全局工具权限策略 ──────────────────────────────────────────────────────────
const globalPolicy = reactive<{ profile: string; allow: string[]; deny: string[]; ask: string[] }>({
  profile: '',
  allow: [],
  deny: [],
  ask: [],
})
const globalPolicyAllowInput = ref('')
const globalPolicyDenyInput = ref('')
const globalPolicyAskInput = ref('')
const globalPolicySaving = ref(false)
const globalPolicySaved = ref(false)

async function loadGlobalPolicy() {
  try {
    const res = await configApi.get()
    const p = res.data?.toolPolicy
    globalPolicy.profile = p?.profile || ''
    globalPolicy.allow = p?.allow ? [...p.allow] : []
    globalPolicy.deny = p?.deny ? [...p.deny] : []
    globalPolicy.ask = p?.ask ? [...p.ask] : []
  } catch {}
}

function applyGlobalPreset(kind: 'readonly' | 'office' | 'business' | 'coding') {
  if (kind === 'readonly') {
    globalPolicy.profile = 'readonly'
    globalPolicy.allow = []
    globalPolicy.deny = ['group:runtime', 'write', 'edit']
    globalPolicy.ask = []
  } else if (kind === 'office') {
    globalPolicy.profile = 'office'
    globalPolicy.allow = []
    globalPolicy.deny = ['group:runtime']
    globalPolicy.ask = ['send_message', 'send_file']
  } else if (kind === 'business') {
    globalPolicy.profile = 'business'
    globalPolicy.allow = []
    globalPolicy.deny = ['group:runtime']
    globalPolicy.ask = ['group:biz', 'send_message']
  } else {
    globalPolicy.profile = 'coding'
    globalPolicy.allow = []
    globalPolicy.deny = []
    globalPolicy.ask = ['exec']
  }
  ElMessage.info('已填充岗位策略预设，点击「保存全局策略」生效')
}

function addGlobalTag(type: 'allow' | 'deny' | 'ask') {
  const input = type === 'allow'
    ? globalPolicyAllowInput
    : type === 'deny'
      ? globalPolicyDenyInput
      : globalPolicyAskInput
  const val = input.value.trim()
  if (!val) return
  if (!globalPolicy[type].includes(val)) globalPolicy[type].push(val)
  input.value = ''
}

async function saveGlobalPolicy() {
  globalPolicySaving.value = true
  try {
    const policy: any = {}
    if (globalPolicy.profile) policy.profile = globalPolicy.profile
    if (globalPolicy.allow.length) policy.allow = globalPolicy.allow
    if (globalPolicy.deny.length) policy.deny = globalPolicy.deny
    if (globalPolicy.ask.length) policy.ask = globalPolicy.ask
    await configApi.patch({ toolPolicy: Object.keys(policy).length ? policy : null })
    globalPolicySaved.value = true
    setTimeout(() => { globalPolicySaved.value = false }, 2000)
    ElMessage.success('全局工具权限已保存，将在下一次任务生效')
  } catch {
    ElMessage.error('保存失败')
  } finally {
    globalPolicySaving.value = false
  }
}

// ── MCP Servers ───────────────────────────────────────────────────────────────
interface MCPServerEntry {
  id: string
  name: string
  transport: 'stdio' | 'http'
  command?: string
  args?: string[]
  env?: Record<string, string>
  url?: string
  headers?: Record<string, string>
  allowLocalhost?: boolean
  enabled: boolean
  status?: string
  toolCount?: number
}

const zyhiveMCPEndpoint = computed(() => {
  const path = apiURL('/mcp')
  return path.startsWith('http') ? path : `${window.location.origin}${path}`
})

const mcpServers = ref<MCPServerEntry[]>([])
const mcpDialogVisible = ref(false)
const editingMCPId = ref('')
const mcpSaving = ref(false)
const mcpForm = reactive({
  name: '',
  transport: 'http' as 'stdio' | 'http',
  command: '',
  url: '',
  allowLocalhost: false,
  enabled: true,
})
const mcpArgsStr = ref('')
const mcpEnvStr = ref('')
const mcpHeadersStr = ref('')

function parseKVLines(raw: string, sep: string): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  for (const line of raw.split('\n')) {
    const t = line.trim()
    if (!t) continue
    const idx = t.indexOf(sep)
    if (idx > 0) {
      out[t.slice(0, idx).trim()] = t.slice(idx + sep.length).trim()
    }
  }
  return Object.keys(out).length ? out : undefined
}

async function loadMCPServers() {
  try {
    const res = await api.get<{ servers: MCPServerEntry[] }>('/mcp/servers')
    mcpServers.value = res.data.servers || []
  } catch {}
}

function openAddMCP() {
  editingMCPId.value = ''
  Object.assign(mcpForm, { name: '', transport: 'http', command: '', url: '', allowLocalhost: false, enabled: true })
  mcpArgsStr.value = ''
  mcpEnvStr.value = ''
  mcpHeadersStr.value = ''
  mcpDialogVisible.value = true
}

function openEditMCP(row: MCPServerEntry) {
  editingMCPId.value = row.id
  Object.assign(mcpForm, {
    name: row.name,
    transport: row.transport || 'http',
    command: row.command || '',
    url: row.url || '',
    allowLocalhost: !!row.allowLocalhost,
    enabled: row.enabled !== false,
  })
  mcpArgsStr.value = (row.args || []).join(' ')
  mcpEnvStr.value = Object.entries(row.env || {}).map(([k, v]) => `${k}=${v}`).join('\n')
  mcpHeadersStr.value = Object.entries(row.headers || {}).map(([k, v]) => `${k}: ${v}`).join('\n')
  mcpDialogVisible.value = true
}

async function saveMCP() {
  if (!mcpForm.name.trim()) { ElMessage.warning('请填写服务器名称'); return }
  if (mcpForm.transport === 'http' && !mcpForm.url.trim()) { ElMessage.warning('请填写服务 URL'); return }
  if (mcpForm.transport === 'stdio' && !mcpForm.command.trim()) { ElMessage.warning('请填写可执行命令'); return }
  mcpSaving.value = true
  try {
    const payload: any = {
      name: mcpForm.name.trim(),
      transport: mcpForm.transport,
      enabled: mcpForm.enabled,
    }
    if (mcpForm.transport === 'http') {
      payload.url = mcpForm.url.trim()
      payload.allowLocalhost = mcpForm.allowLocalhost
      const hdrs = parseKVLines(mcpHeadersStr.value, ':')
      if (hdrs) payload.headers = hdrs
    } else {
      payload.command = mcpForm.command.trim()
      payload.args = mcpArgsStr.value.trim() ? mcpArgsStr.value.trim().split(/\s+/) : []
      const env = parseKVLines(mcpEnvStr.value, '=')
      if (env) payload.env = env
    }
    if (editingMCPId.value) {
      await api.patch(`/mcp/servers/${editingMCPId.value}`, payload)
    } else {
      await api.post('/mcp/servers', payload)
    }
    ElMessage.success('MCP 服务器已保存')
    mcpDialogVisible.value = false
    await loadMCPServers()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || '保存失败')
  } finally {
    mcpSaving.value = false
  }
}

async function testMCP(row: MCPServerEntry) {
  try {
    const res = await api.post<{ status: string; toolCount?: number; error?: string }>(`/mcp/servers/${row.id}/test`)
    if (res.data.status === 'ok') {
      ElMessage.success(`连接成功，已发现 ${res.data.toolCount ?? 0} 个工具`)
    } else {
      ElMessage.error(`探测失败：${res.data.error || '未知错误'}`)
    }
    await loadMCPServers()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || '探测失败')
  }
}

async function deleteMCP(row: MCPServerEntry) {
  try {
    await ElMessageBox.confirm(`确定删除 MCP 服务器「${row.name}」？`, '确认删除', { type: 'warning' })
    await api.delete(`/mcp/servers/${row.id}`)
    ElMessage.success('已删除')
    await loadMCPServers()
  } catch {}
}

onMounted(() => { loadList(); loadGlobalPolicy(); loadMCPServers() })
</script>
