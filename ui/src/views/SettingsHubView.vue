<template>
  <HubLayout
    title="设置"
    subtitle="模型供应商、工具与安全策略、观测审计与系统更新"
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
  { key: 'models', label: '模型与厂商' },
  { key: 'tools', label: '工具与 MCP' },
  { key: 'traces', label: '运行追踪' },
  { key: 'usage', label: '用量统计' },
  { key: 'audit', label: '工具审计' },
  { key: 'logs', label: '系统日志' },
  { key: 'system', label: '系统与更新' },
]
</script>
