<template>
  <HubLayout
    title="平台治理"
    subtitle="国产与私有大模型配置、岗位权限与审批策略、费用账单、审计追踪与系统升级"
    :tabs="tabs"
    default-tab="models"
  >
    <template #default="{ activeTab }">
      <ModelsView v-if="activeTab === 'models'" />
      <ToolsView v-else-if="activeTab === 'tools'" />
      <RunsTraceView v-else-if="activeTab === 'traces'" />
      <UsageView v-else-if="activeTab === 'usage'" />
      <ToolAuditView v-else-if="activeTab === 'audit'" />
      <LogsView v-else-if="activeTab === 'logs'" />
      <SettingsView v-else-if="activeTab === 'system'" />
    </template>
  </HubLayout>
</template>

<script setup lang="ts">
import { defineAsyncComponent } from 'vue'
import HubLayout, { type HubTab } from '../components/HubLayout.vue'

const ModelsView = defineAsyncComponent(() => import('./ModelsView.vue'))
const ToolsView = defineAsyncComponent(() => import('./ToolsView.vue'))
const RunsTraceView = defineAsyncComponent(() => import('./RunsTraceView.vue'))
const UsageView = defineAsyncComponent(() => import('./UsageView.vue'))
const ToolAuditView = defineAsyncComponent(() => import('./ToolAuditView.vue'))
const LogsView = defineAsyncComponent(() => import('./LogsView.vue'))
const SettingsView = defineAsyncComponent(() => import('./SettingsView.vue'))

const tabs: HubTab[] = [
  { key: 'models', label: '大模型配置' },
  { key: 'tools', label: '权限策略与 MCP' },
  { key: 'traces', label: '运行追踪' },
  { key: 'usage', label: '费用与用量' },
  { key: 'audit', label: '安全审计' },
  { key: 'logs', label: '运行日志' },
  { key: 'system', label: '系统与升级' },
]
</script>
