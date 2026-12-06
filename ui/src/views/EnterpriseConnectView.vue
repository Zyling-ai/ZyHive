<template>
  <div class="ent-page">
    <div class="ent-header">
      <div>
        <h2 class="ent-title">企业系统接入中心</h2>
        <p class="ent-subtitle">
          无需推翻公司现有 ERP / CRM / OA / 低代码平台，双向无缝打通：让 AI 调用企业业务接口，也让现有系统通过标准网关调用数字员工。
        </p>
      </div>
    </div>

    <el-tabs v-model="activeSubTab" class="ent-tabs">
      <!-- ══ Tab 1: 下行连接器（AI 调企业 ERP / CRM / OA）══ -->
      <el-tab-pane label="🔌 业务系统接口（AI 调 ERP/CRM/OA）" name="connectors">
        <div class="section-bar">
          <div>
            <div class="sec-title">零代码 HTTP 业务连接器（自动挂载为 <code>biz__&lt;id&gt;</code> 工具）</div>
            <div class="sec-desc">
              每个连接器均受成员工具权限（<code>group:biz</code> / <code>business</code> 角色策略）、人工审批（<code>ask</code>）与审计日志统一管控。内网系统请勾选「允许公司内网访问」。
            </div>
          </div>
          <el-button type="primary" @click="openNewConnector">
            <el-icon><Plus /></el-icon> 新建业务接口
          </el-button>
        </div>

        <!-- 4 大传统企业一键模板 -->
        <div class="tpl-strip">
          <span class="tpl-strip-label">企业常用模板：</span>
          <button v-for="tpl in connectorTemplates" :key="tpl.id" type="button" class="tpl-pill" @click="applyConnectorTemplate(tpl)">
            {{ tpl.icon }} {{ tpl.name }}
          </button>
        </div>

        <el-card shadow="never" class="ent-card">
          <el-table :data="connectors" v-loading="connLoading" stripe empty-text="暂未配置企业业务接口，点击上方模板 1 分钟接入 ERP / CRM / OA">
            <el-table-column label="接口名称" min-width="180">
              <template #default="{ row }">
                <div class="conn-name-cell">
                  <strong>{{ row.name }}</strong>
                  <code class="tool-pill">{{ row.toolName || ('biz__' + row.id) }}</code>
                </div>
                <div class="conn-desc">{{ row.description }}</div>
              </template>
            </el-table-column>
            <el-table-column label="分类" width="90">
              <template #default="{ row }">
                <el-tag size="small" effect="plain">{{ row.category || '业务' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="请求方式 & 地址" min-width="240">
              <template #default="{ row }">
                <el-tag size="small" :type="row.method === 'GET' ? 'success' : 'warning'" style="margin-right:6px">{{ row.method }}</el-tag>
                <code class="url-code">{{ row.url }}</code>
                <div style="margin-top:4px;display:flex;gap:6px">
                  <el-tag v-if="row.allowPrivateNetwork" size="small" type="info" effect="plain">内网放行</el-tag>
                  <el-tag v-if="row.readOnly !== false" size="small" type="success" effect="plain">只读查询</el-tag>
                  <el-tag v-else size="small" type="danger" effect="plain">写操作（建议配审批）</el-tag>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="90">
              <template #default="{ row }">
                <el-tag size="small" :type="!row.enabled ? 'info' : row.status === 'ok' ? 'success' : row.status === 'error' ? 'danger' : 'warning'">
                  {{ !row.enabled ? '停用' : row.status === 'ok' ? '正常' : row.status === 'error' ? '异常' : '待测' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="210" fixed="right">
              <template #default="{ row }">
                <el-button size="small" @click="openTestConnector(row)">试调</el-button>
                <el-button size="small" @click="openEditConnector(row)">编辑</el-button>
                <el-button size="small" type="danger" plain @click="deleteConnector(row)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-tab-pane>

      <!-- ══ Tab 2: 上行开放网关 & Webhook（ERP / OA / 低代码调 AI）══ -->
      <el-tab-pane label="🌐 开放网关与 Webhook（现有系统调 AI）" name="gateway">
        <div class="gw-grid">
          <!-- OpenAI 兼容网关 -->
          <el-card shadow="never" class="ent-card">
            <template #header>
              <div class="card-head">
                <strong>OpenAI 兼容企业网关</strong>
                <el-tag size="small" type="success">标准协议 · 零改造成本</el-tag>
              </div>
            </template>
            <p class="gw-desc">
              兼容所有 OpenAI SDK、Dify、FastGPT、n8n、LangChain 及企业自研 Java / Python / Node 系统。只需把 <code>base_url</code> 指向 ZyHive，即可调用带公司知识库、记忆与权限治理的数字员工。
            </p>
            <div class="gw-field">
              <label>选择目标数字员工（生成调用示例）</label>
              <el-select v-model="selectedGatewayAgent" style="width:100%" placeholder="选择数字员工">
                <el-option v-for="a in agentList" :key="a.id" :label="`${a.name}（model: zyhive/${a.id}）`" :value="a.id" />
              </el-select>
            </div>
            <div class="gw-field">
              <label>网关 Base URL</label>
              <div class="copy-line">
                <code>{{ gatewayOrigin }}/v1</code>
                <el-button size="small" link type="primary" @click="copyText(gatewayOrigin + '/v1')">复制</el-button>
              </div>
            </div>
            <div class="gw-field">
              <label>curl 调用示例（支持 <code>stream: true</code>）</label>
              <pre class="code-box">{{ curlOpenAIExample }}</pre>
              <el-button size="small" @click="copyText(curlOpenAIExample)">复制 curl 命令</el-button>
            </div>
            <div class="gw-field">
              <label>Python SDK 示例</label>
              <pre class="code-box">{{ pythonOpenAIExample }}</pre>
              <el-button size="small" @click="copyText(pythonOpenAIExample)">复制 Python 代码</el-button>
            </div>
          </el-card>

          <!-- 事件触发 Webhook + 在线调试 -->
          <el-card shadow="never" class="ent-card">
            <template #header>
              <div class="card-head">
                <strong>企业事件 Webhook（OA / ERP / 宜搭 / 简道云）</strong>
                <el-tag size="small" type="primary">同步 / 异步触发</el-tag>
              </div>
            </template>
            <p class="gw-desc">
              在泛微 OA、致远 OA、金蝶/用友 ERP、钉钉宜搭或简道云的审批/预警节点配置 HTTP Webhook，业务事件发生时自动唤醒数字员工分析处理。
            </p>
            <div class="gw-field">
              <label>Webhook 触发地址（POST + Bearer Token）</label>
              <div class="copy-line">
                <code>{{ webhookUrl }}</code>
                <el-button size="small" link type="primary" @click="copyText(webhookUrl)">复制</el-button>
              </div>
            </div>

            <div class="gw-field">
              <label>在线调试事件触发</label>
              <el-input v-model="whTest.event" placeholder="事件标识，如 erp.stock_low" style="margin-bottom:8px" />
              <el-input v-model="whTest.title" placeholder="事件标题，如 华东仓 SKU-882 库存预警" style="margin-bottom:8px" />
              <el-input v-model="whTest.prompt" type="textarea" :rows="2" placeholder="给数字员工的处理指令" style="margin-bottom:8px" />
              <el-input v-model="whTest.payload" type="textarea" :rows="3" placeholder='JSON 业务数据，如 {"sku":"SKU-882","stock":12}' style="margin-bottom:8px;font-family:monospace" />
              <div style="display:flex;align-items:center;justify-content:space-between;gap:10px">
                <el-checkbox v-model="whTest.async">异步后台执行（返回 taskId，适合耗时审批流）</el-checkbox>
                <el-button type="primary" :loading="whTesting" :disabled="!selectedGatewayAgent" @click="runWebhookTest">
                  发送测试事件
                </el-button>
              </div>
            </div>

            <div v-if="whResult" class="gw-field">
              <label>返回结果</label>
              <pre class="code-box result-box">{{ whResult }}</pre>
            </div>
          </el-card>
        </div>
      </el-tab-pane>

      <!-- ══ Tab 3: 企业制度与业务知识一键批量导入 ══ -->
      <el-tab-pane label="📚 企业制度与知识批量导入" name="knowledge-import">
        <el-card shadow="never" class="ent-card">
          <div class="ki-intro">
            <div>
              <div class="sec-title">3 分钟把公司制度、产品手册、报价表与 FAQ 沉淀为共享知识库</div>
              <div class="sec-desc">
                批量导入的文档会写入共享项目空间，全公司有权限的数字员工均可直接检索引用（支持 <code>.md / .txt / .csv / .json / .yaml / .sql</code>）。
              </div>
            </div>
            <el-button type="success" plain :loading="creatingKB" @click="createDefaultKBProject">
              ✨ 一键创建「公司制度与产品知识库」
            </el-button>
          </div>

          <div class="ki-controls">
            <div class="ki-field">
              <label>目标共享项目</label>
              <el-select v-model="importProjectId" placeholder="请选择要导入的目标项目" style="width:280px">
                <el-option v-for="p in projectList" :key="p.id" :label="`${p.name} (${p.id})`" :value="p.id" />
              </el-select>
            </div>
            <div class="ki-field">
              <label>目标子目录（可选）</label>
              <el-input v-model="importSubdir" placeholder="例如 制度文档 或 产品资料" style="width:220px" />
            </div>
          </div>

          <div
            class="drop-zone"
            :class="{ over: importDragOver }"
            @dragover.prevent="importDragOver = true"
            @dragleave="importDragOver = false"
            @drop.prevent="onImportDrop"
            @click="importFileInput?.click()"
          >
            <input ref="importFileInput" type="file" multiple accept=".md,.markdown,.txt,.csv,.tsv,.json,.yaml,.yml,.sql,.xml,.log" hidden @change="onImportSelect" />
            <div class="dz-icon">📂</div>
            <div class="dz-title">拖拽多个制度文件/资料表到此处，或点击选择文件</div>
            <div class="dz-hint">自动保留文件名并批量上传至所选共享项目；同名文件将自动覆盖更新</div>
          </div>

          <div v-if="importQueue.length" class="import-list">
            <div v-for="(item, idx) in importQueue" :key="idx" class="import-row">
              <span class="ir-name">{{ item.targetPath }}</span>
              <span class="ir-size">{{ (item.size / 1024).toFixed(1) }} KB</span>
              <el-tag size="small" :type="item.status === 'done' ? 'success' : item.status === 'error' ? 'danger' : 'info'">
                {{ item.status === 'done' ? '已导入 ✓' : item.status === 'error' ? ('失败: ' + item.error) : '导入中…' }}
              </el-tag>
            </div>
          </div>
        </el-card>
      </el-tab-pane>
    </el-tabs>

    <!-- 新建/编辑业务连接器弹窗 -->
    <el-dialog v-model="connDialogOpen" :title="connEditingId ? '编辑企业业务接口' : '新建企业业务接口'" width="640px" destroy-on-close>
      <el-form :model="connForm" label-width="115px">
        <el-form-item label="接口 ID" required>
          <el-input v-model="connForm.id" :disabled="!!connEditingId" placeholder="小写字母/数字/下划线，如 erp_order_query" />
          <div class="form-hint">数字员工将通过工具名 <code>biz__{{ connForm.id || 'xxx' }}</code> 调用此接口</div>
        </el-form-item>
        <el-form-item label="接口名称" required>
          <el-input v-model="connForm.name" placeholder="如：ERP 订单与发货状态查询" />
        </el-form-item>
        <el-form-item label="业务用途说明" required>
          <el-input v-model="connForm.description" type="textarea" :rows="2" placeholder="清楚描述此接口何时使用、返回什么数据，AI 会据此决定是否调用" />
        </el-form-item>
        <div class="two-cols">
          <el-form-item label="系统分类">
            <el-select v-model="connForm.category" style="width:100%">
              <el-option label="ERP" value="ERP" />
              <el-option label="CRM" value="CRM" />
              <el-option label="OA" value="OA" />
              <el-option label="财务/税务" value="财务" />
              <el-option label="知识/工单" value="工单" />
              <el-option label="自定义" value="自定义" />
            </el-select>
          </el-form-item>
          <el-form-item label="HTTP 方法" required>
            <el-select v-model="connForm.method" style="width:100%">
              <el-option label="GET（查询）" value="GET" />
              <el-option label="POST（查询/提交）" value="POST" />
              <el-option label="PUT" value="PUT" />
              <el-option label="PATCH" value="PATCH" />
            </el-select>
          </el-form-item>
        </div>
        <el-form-item label="接口 URL" required>
          <el-input v-model="connForm.url" placeholder="支持 {{参数名}} 占位，如 http://10.0.1.20:8080/api/orders?orderNo={{orderNo}}" />
        </el-form-item>
        <el-form-item label="请求头 (JSON)">
          <el-input v-model="connForm.headersJson" type="textarea" :rows="2" placeholder='如 {"Authorization": "Bearer xxx", "X-Corp-Id": "1001"}' style="font-family:monospace" />
          <div class="form-hint">含 token/key/authorization 的请求头会自动脱敏，编辑时保持原脱敏值不覆盖真实密钥</div>
        </el-form-item>
        <el-form-item v-if="connForm.method !== 'GET'" label="Body 模板">
          <el-input v-model="connForm.bodyTemplate" type="textarea" :rows="3" placeholder='留空则自动发送参数 JSON；也可填模板如 {"orderNo": "{{orderNo}}"}' style="font-family:monospace" />
        </el-form-item>
        <el-form-item label="入参定义">
          <div class="param-editor">
            <div v-for="(p, pi) in connForm.params" :key="pi" class="param-row">
              <el-input v-model="p.name" placeholder="参数名" size="small" style="width:110px" />
              <el-select v-model="p.type" size="small" style="width:88px">
                <el-option label="string" value="string" />
                <el-option label="number" value="number" />
                <el-option label="boolean" value="boolean" />
              </el-select>
              <el-input v-model="p.description" placeholder="中文说明" size="small" style="flex:1" />
              <el-checkbox v-model="p.required" size="small">必填</el-checkbox>
              <el-button size="small" text type="danger" @click="connForm.params.splice(pi, 1)">删</el-button>
            </div>
            <el-button size="small" plain @click="connForm.params.push({ name: '', type: 'string', description: '', required: true })">
              + 添加参数
            </el-button>
          </div>
        </el-form-item>
        <el-form-item label="安全与网络">
          <div style="display:flex;gap:18px;flex-wrap:wrap">
            <el-checkbox v-model="connForm.allowPrivateNetwork">允许访问公司内网/局域网地址</el-checkbox>
            <el-checkbox v-model="connForm.readOnly">只读查询接口</el-checkbox>
            <el-checkbox v-model="connForm.enabled">启用</el-checkbox>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="connDialogOpen = false">取消</el-button>
        <el-button type="primary" :loading="connSaving" @click="saveConnector">保存接口</el-button>
      </template>
    </el-dialog>

    <!-- 试调业务连接器弹窗 -->
    <el-dialog v-model="testDialogOpen" :title="`试调业务接口 · ${testingTarget?.name || ''}`" width="540px">
      <div v-if="testingTarget" style="display:flex;flex-direction:column;gap:12px">
        <div class="form-hint">工具名：<code>{{ testingTarget.toolName || ('biz__' + testingTarget.id) }}</code> · {{ testingTarget.method }} {{ testingTarget.url }}</div>
        <div>
          <div style="font-size:12px;font-weight:600;margin-bottom:6px">测试入参（JSON）</div>
          <el-input v-model="testArgsJson" type="textarea" :rows="4" style="font-family:monospace" />
        </div>
        <div style="display:flex;justify-content:flex-end">
          <el-button type="primary" :loading="testRunning" @click="runConnectorTest">执行实时调用</el-button>
        </div>
        <div v-if="testResult">
          <el-tag :type="testResult.status === 'ok' ? 'success' : 'danger'" size="small" style="margin-bottom:6px">
            {{ testResult.status === 'ok' ? '调用成功' : '调用失败' }} · {{ testResult.latencyMs }} ms
          </el-tag>
          <div v-if="testResult.error" style="color:#dc2626;font-size:12px;margin-bottom:6px">{{ testResult.error }}</div>
          <pre class="code-box result-box">{{ testResult.output || '（空响应）' }}</pre>
        </div>
      </div>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import api, {
  agents as agentsApi,
  connectorsApi,
  projects as projectsApi,
  type AgentInfo,
  type EnterpriseConnector,
  type EnterpriseConnectorParam,
  type ProjectInfo,
} from '../api'

const activeSubTab = ref('connectors')

// ── Tab 1: Connectors ───────────────────────────────────────────────────────
const connectors = ref<EnterpriseConnector[]>([])
const connLoading = ref(false)
const connDialogOpen = ref(false)
const connEditingId = ref('')
const connSaving = ref(false)

const connForm = reactive({
  id: '',
  name: '',
  description: '',
  category: 'ERP',
  method: 'GET',
  url: '',
  headersJson: '{}',
  bodyTemplate: '',
  params: [] as EnterpriseConnectorParam[],
  allowPrivateNetwork: true,
  readOnly: true,
  enabled: true,
})

const connectorTemplates = [
  {
    id: 'erp_order_query',
    icon: '📦',
    name: 'ERP 订单与库存查询',
    description: '按订单号或物料编码查询企业 ERP 系统中的订单发货进度与仓库实时库存',
    category: 'ERP',
    method: 'GET',
    url: 'http://10.0.0.10:8080/api/erp/orders?orderNo={{orderNo}}',
    headersJson: '{\n  "X-ERP-Token": "替换为ERP接口密钥"\n}',
    bodyTemplate: '',
    allowPrivateNetwork: true,
    readOnly: true,
    params: [{ name: 'orderNo', type: 'string', description: 'ERP 订单编号，如 SO2026001', required: true }],
  },
  {
    id: 'crm_customer_info',
    icon: '🤝',
    name: 'CRM 客户档案与回款',
    description: '按客户名称或客户编号查询 CRM 客户等级、联系人、历史合同与应收回款状态',
    category: 'CRM',
    method: 'GET',
    url: 'http://10.0.0.11:8080/api/crm/customers?keyword={{keyword}}',
    headersJson: '{\n  "Authorization": "Bearer 替换为CRM令牌"\n}',
    bodyTemplate: '',
    allowPrivateNetwork: true,
    readOnly: true,
    params: [{ name: 'keyword', type: 'string', description: '客户公司全称或简称', required: true }],
  },
  {
    id: 'oa_approval_status',
    icon: '📝',
    name: 'OA 审批单进度查询',
    description: '按审批单号或申请人查询泛微/致远/钉钉 OA 当前审批节点与耗时',
    category: 'OA',
    method: 'POST',
    url: 'http://10.0.0.12:8080/api/oa/workflow/status',
    headersJson: '{\n  "Authorization": "Bearer 替换为OA密钥"\n}',
    bodyTemplate: '{\n  "billNo": "{{billNo}}"\n}',
    allowPrivateNetwork: true,
    readOnly: true,
    params: [{ name: 'billNo', type: 'string', description: 'OA 流程/审批单号', required: true }],
  },
  {
    id: 'ticket_kb_search',
    icon: '🎫',
    name: '企业内网工单/知识检索',
    description: '检索内部 IT 工单系统或知识库中的历史故障处理方案与标准答复',
    category: '工单',
    method: 'GET',
    url: 'http://10.0.0.13:8080/api/kb/search?q={{query}}',
    headersJson: '{}',
    bodyTemplate: '',
    allowPrivateNetwork: true,
    readOnly: true,
    params: [{ name: 'query', type: 'string', description: '检索关键词', required: true }],
  },
]

async function loadConnectors() {
  connLoading.value = true
  try {
    const res = await connectorsApi.list()
    connectors.value = res.data.connectors || []
  } catch {
    connectors.value = []
  } finally {
    connLoading.value = false
  }
}

function openNewConnector() {
  connEditingId.value = ''
  Object.assign(connForm, {
    id: '',
    name: '',
    description: '',
    category: 'ERP',
    method: 'GET',
    url: '',
    headersJson: '{}',
    bodyTemplate: '',
    params: [{ name: 'keyword', type: 'string', description: '查询关键词', required: true }],
    allowPrivateNetwork: true,
    readOnly: true,
    enabled: true,
  })
  connDialogOpen.value = true
}

function applyConnectorTemplate(tpl: typeof connectorTemplates[number]) {
  connEditingId.value = ''
  Object.assign(connForm, {
    id: tpl.id,
    name: tpl.name,
    description: tpl.description,
    category: tpl.category,
    method: tpl.method,
    url: tpl.url,
    headersJson: tpl.headersJson,
    bodyTemplate: tpl.bodyTemplate,
    params: tpl.params.map(p => ({ ...p })),
    allowPrivateNetwork: tpl.allowPrivateNetwork,
    readOnly: tpl.readOnly,
    enabled: true,
  })
  connDialogOpen.value = true
}

function openEditConnector(row: EnterpriseConnector) {
  connEditingId.value = row.id
  Object.assign(connForm, {
    id: row.id,
    name: row.name,
    description: row.description,
    category: row.category || '业务',
    method: row.method || 'GET',
    url: row.url,
    headersJson: JSON.stringify(row.headers || {}, null, 2),
    bodyTemplate: row.bodyTemplate || '',
    params: (row.params || []).map(p => ({ ...p })),
    allowPrivateNetwork: !!row.allowPrivateNetwork,
    readOnly: row.readOnly !== false,
    enabled: row.enabled,
  })
  connDialogOpen.value = true
}

async function saveConnector() {
  if (!connForm.id.trim() || !connForm.name.trim() || !connForm.url.trim()) {
    ElMessage.warning('请填写接口 ID、名称与 URL')
    return
  }
  let headers: Record<string, string> = {}
  if (connForm.headersJson.trim()) {
    try {
      headers = JSON.parse(connForm.headersJson)
    } catch {
      ElMessage.error('请求头 JSON 格式有误，请检查')
      return
    }
  }
  const cleanParams = connForm.params.filter(p => p.name.trim())
  const payload: Partial<EnterpriseConnector> = {
    id: connForm.id.trim(),
    name: connForm.name.trim(),
    description: connForm.description.trim() || connForm.name.trim(),
    category: connForm.category,
    method: connForm.method,
    url: connForm.url.trim(),
    headers,
    bodyTemplate: connForm.bodyTemplate,
    params: cleanParams,
    allowPrivateNetwork: connForm.allowPrivateNetwork,
    readOnly: connForm.readOnly,
    enabled: connForm.enabled,
  }
  connSaving.value = true
  try {
    if (connEditingId.value) {
      await connectorsApi.update(connEditingId.value, payload)
      ElMessage.success('业务接口已更新')
    } else {
      await connectorsApi.create(payload)
      ElMessage.success(`业务接口已创建，已挂载为 biz__${payload.id}`)
    }
    connDialogOpen.value = false
    await loadConnectors()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || '保存失败')
  } finally {
    connSaving.value = false
  }
}

async function deleteConnector(row: EnterpriseConnector) {
  try {
    await ElMessageBox.confirm(`确定删除业务接口「${row.name}」(${row.toolName || row.id})？`, '删除确认', { type: 'warning' })
    await connectorsApi.delete(row.id)
    ElMessage.success('已删除')
    await loadConnectors()
  } catch {}
}

// Live connector test
const testDialogOpen = ref(false)
const testingTarget = ref<EnterpriseConnector | null>(null)
const testArgsJson = ref('{}')
const testRunning = ref(false)
const testResult = ref<{ status: string; latencyMs: number; output: string; error?: string } | null>(null)

function openTestConnector(row: EnterpriseConnector) {
  testingTarget.value = row
  const sample: Record<string, any> = {}
  for (const p of row.params || []) {
    sample[p.name] = p.default || (p.type === 'number' ? 1 : p.type === 'boolean' ? true : 'TEST-001')
  }
  testArgsJson.value = JSON.stringify(sample, null, 2)
  testResult.value = null
  testDialogOpen.value = true
}

async function runConnectorTest() {
  if (!testingTarget.value) return
  let args: Record<string, any> = {}
  try {
    args = JSON.parse(testArgsJson.value || '{}')
  } catch {
    ElMessage.error('测试入参 JSON 格式有误')
    return
  }
  testRunning.value = true
  try {
    const res = await connectorsApi.test(testingTarget.value.id, args)
    testResult.value = res.data
    await loadConnectors()
  } catch (e: any) {
    testResult.value = { status: 'error', latencyMs: 0, output: '', error: e?.response?.data?.error || e?.message || '调用失败' }
  } finally {
    testRunning.value = false
  }
}

// ── Tab 2: OpenAI Gateway & Webhook ─────────────────────────────────────────
const agentList = ref<AgentInfo[]>([])
const selectedGatewayAgent = ref('')
const gatewayOrigin = computed(() => window.location.origin)
const webhookUrl = computed(() => `${gatewayOrigin.value}/api/webhooks/trigger/${selectedGatewayAgent.value || '<员工ID>'}`)

const curlOpenAIExample = computed(() => {
  const aid = selectedGatewayAgent.value || 'main'
  return `curl -X POST "${gatewayOrigin.value}/v1/chat/completions" \\
  -H "Authorization: Bearer <您的ZyHive访问令牌>" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "zyhive/${aid}",
    "user": "erp-user-001",
    "messages": [{"role": "user", "content": "请汇总今日待处理事项"}]
  }'`
})

const pythonOpenAIExample = computed(() => {
  const aid = selectedGatewayAgent.value || 'main'
  return `from openai import OpenAI

client = OpenAI(base_url="${gatewayOrigin.value}/v1", api_key="<您的ZyHive访问令牌>")
resp = client.chat.completions.create(
    model="zyhive/${aid}",
    user="oa-workflow-1001",
    messages=[{"role": "user", "content": "请按公司财务制度初审这份差旅报销单"}],
)
print(resp.choices[0].message.content)`
})

const whTest = reactive({
  event: 'erp.order_alert',
  title: '大客户订单交期风险预警',
  prompt: '请结合交期与库存情况给出 3 条可执行应对建议',
  payload: '{\n  "orderNo": "SO-2026-889",\n  "customer": "华东精工制造",\n  "delayDays": 3\n}',
  async: true,
})
const whTesting = ref(false)
const whResult = ref('')

async function runWebhookTest() {
  if (!selectedGatewayAgent.value) return
  let parsedPayload: any = undefined
  if (whTest.payload.trim()) {
    try {
      parsedPayload = JSON.parse(whTest.payload)
    } catch {
      ElMessage.error('业务数据 JSON 格式有误')
      return
    }
  }
  whTesting.value = true
  whResult.value = ''
  try {
    const res = await api.post(`/webhooks/trigger/${encodeURIComponent(selectedGatewayAgent.value)}`, {
      event: whTest.event,
      title: whTest.title,
      prompt: whTest.prompt,
      payload: parsedPayload,
      async: whTest.async,
    })
    whResult.value = JSON.stringify(res.data, null, 2)
    ElMessage.success(whTest.async ? '异步事件已投递至后台任务队列' : '同步事件执行完成')
  } catch (e: any) {
    whResult.value = JSON.stringify(e?.response?.data || { error: e?.message }, null, 2)
    ElMessage.error('事件触发失败')
  } finally {
    whTesting.value = false
  }
}

// ── Tab 3: Knowledge Batch Import ───────────────────────────────────────────
const projectList = ref<ProjectInfo[]>([])
const importProjectId = ref('')
const importSubdir = ref('公司制度')
const importDragOver = ref(false)
const importFileInput = ref<HTMLInputElement>()
const creatingKB = ref(false)
const importQueue = ref<Array<{ targetPath: string; size: number; status: 'uploading' | 'done' | 'error'; error?: string }>>([])

async function loadProjects() {
  try {
    const res = await projectsApi.list()
    projectList.value = res.data || []
    if (!importProjectId.value && projectList.value.length > 0) {
      importProjectId.value = projectList.value[0]!.id
    }
  } catch {}
}

async function createDefaultKBProject() {
  creatingKB.value = true
  try {
    const id = 'corp-kb'
    const existing = projectList.value.find(p => p.id === id)
    if (existing) {
      importProjectId.value = existing.id
      ElMessage.info('「公司制度与产品知识库」已存在，已自动为您选中')
      return
    }
    const res = await projectsApi.create({
      id,
      name: '公司制度与产品知识库',
      description: '全公司共享的规章制度、产品目录、报价规范、FAQ 与业务 SOP 文档库',
      tags: ['企业知识库', '制度', '全员共享'],
    })
    await loadProjects()
    importProjectId.value = res.data.id
    ElMessage.success('已创建「公司制度与产品知识库」，可直接拖拽导入文档')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || '创建知识库项目失败')
  } finally {
    creatingKB.value = false
  }
}

function onImportDrop(e: DragEvent) {
  importDragOver.value = false
  const fl = e.dataTransfer?.files
  if (fl && fl.length) void processBatchFiles(Array.from(fl))
}

function onImportSelect(e: Event) {
  const input = e.target as HTMLInputElement
  if (input.files && input.files.length) void processBatchFiles(Array.from(input.files))
  input.value = ''
}

async function processBatchFiles(fileList: File[]) {
  if (!importProjectId.value) {
    ElMessage.warning('请先选择目标共享项目，或点击右上角一键创建知识库')
    return
  }
  const subdir = importSubdir.value.trim().replace(/^\/+|\/+$/g, '')
  for (const file of fileList) {
    const targetPath = subdir ? `${subdir}/${file.name}` : file.name
    const rec = reactive({ targetPath, size: file.size, status: 'uploading' as 'uploading' | 'done' | 'error', error: '' })
    importQueue.value.unshift(rec)
    try {
      const content = await file.text()
      await projectsApi.writeFile(importProjectId.value, targetPath, content)
      rec.status = 'done'
    } catch (e: any) {
      rec.status = 'error'
      rec.error = e?.response?.data?.error || e?.message || '上传失败'
    }
  }
}

function copyText(t: string) {
  navigator.clipboard?.writeText(t).then(() => ElMessage.success('已复制'))
}

onMounted(async () => {
  await Promise.all([
    loadConnectors(),
    loadProjects(),
    agentsApi.list().then(r => {
      agentList.value = (r.data || []).filter(a => !a.system)
      if (agentList.value.length > 0) selectedGatewayAgent.value = agentList.value[0]!.id
    }).catch(() => {}),
  ])
})
</script>

<style scoped>
.ent-page { display: flex; flex-direction: column; gap: 14px; }
.ent-header { display: flex; justify-content: space-between; align-items: flex-start; }
.ent-title { margin: 0 0 4px; font-size: 20px; font-weight: 700; color: #0f172a; }
.ent-subtitle { margin: 0; font-size: 13px; color: #64748b; }

.section-bar { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; margin-bottom: 12px; flex-wrap: wrap; }
.sec-title { font-weight: 600; font-size: 14px; color: #0f172a; margin-bottom: 3px; }
.sec-desc { font-size: 12.5px; color: #64748b; }
.sec-title code, .sec-desc code { background: #f1f5f9; padding: 1px 5px; border-radius: 4px; font-size: 11.5px; color: #0f172a; }

.tpl-strip { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 12px; }
.tpl-strip-label { font-size: 12px; color: #64748b; font-weight: 500; }
.tpl-pill {
  background: #f8fafc;
  border: 1px solid #e2e8f0;
  border-radius: 999px;
  padding: 5px 12px;
  font-size: 12px;
  color: #1e293b;
  cursor: pointer;
  transition: all .12s;
}
.tpl-pill:hover { background: #eff6ff; border-color: #93c5fd; color: #1d4ed8; }

.ent-card { border-radius: 10px; }
.conn-name-cell { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.tool-pill { background: #f1f5f9; color: #0f172a; padding: 1px 6px; border-radius: 4px; font-size: 11.5px; }
.conn-desc { font-size: 12px; color: #64748b; margin-top: 2px; }
.url-code { font-size: 11.5px; color: #334155; word-break: break-all; }

.gw-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(380px, 1fr)); gap: 14px; }
.card-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.gw-desc { margin: 0 0 14px; font-size: 12.5px; color: #475569; line-height: 1.55; }
.gw-field { margin-bottom: 14px; }
.gw-field label { display: block; font-size: 12px; font-weight: 600; color: #334155; margin-bottom: 6px; }
.copy-line {
  display: flex; align-items: center; justify-content: space-between; gap: 8px;
  background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 6px; padding: 6px 10px;
}
.copy-line code { font-size: 12px; color: #0f172a; word-break: break-all; }
.code-box {
  margin: 0 0 8px;
  padding: 10px 12px;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 8px;
  font-size: 11.5px;
  line-height: 1.5;
  overflow-x: auto;
  white-space: pre-wrap;
  word-break: break-all;
}
.result-box { max-height: 220px; overflow-y: auto; }

.ki-intro { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; margin-bottom: 16px; }
.ki-controls { display: flex; gap: 16px; flex-wrap: wrap; margin-bottom: 16px; }
.ki-field label { display: block; font-size: 12px; font-weight: 600; color: #334155; margin-bottom: 6px; }
.drop-zone {
  border: 2px dashed #cbd5e1;
  border-radius: 12px;
  padding: 36px 20px;
  text-align: center;
  background: #f8fafc;
  cursor: pointer;
  transition: all .15s;
}
.drop-zone:hover, .drop-zone.over { border-color: #2563eb; background: #eff6ff; }
.dz-icon { font-size: 36px; margin-bottom: 8px; }
.dz-title { font-size: 14px; font-weight: 600; color: #1e293b; margin-bottom: 4px; }
.dz-hint { font-size: 12px; color: #64748b; }

.import-list { margin-top: 16px; display: flex; flex-direction: column; gap: 6px; }
.import-row {
  display: flex; align-items: center; gap: 10px;
  padding: 8px 12px; background: #f8fafc; border-radius: 6px; font-size: 12.5px;
}
.ir-name { flex: 1; font-family: monospace; color: #0f172a; }
.ir-size { color: #94a3b8; font-size: 11.5px; }

.two-cols { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.form-hint { font-size: 11.5px; color: #64748b; margin-top: 4px; }
.param-editor { width: 100%; display: flex; flex-direction: column; gap: 6px; }
.param-row { display: flex; align-items: center; gap: 6px; }
</style>
