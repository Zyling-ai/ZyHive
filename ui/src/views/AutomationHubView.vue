<template>
  <HubLayout
    title="自动化与接入"
    subtitle="后台任务调度、运行追踪、定时任务、企业办公渠道与业务系统接入"
    :tabs="tabs"
    default-tab="tasks"
  >
    <template #default="{ activeTab }">
      <SubagentsView v-if="activeTab === 'tasks'" />
      <RunsTraceView v-else-if="activeTab === 'runs'" />
      <CronView v-else-if="activeTab === 'cron'" />
      <ChannelsView v-else-if="activeTab === 'channels'" />
      <EnterpriseConnectView v-else-if="activeTab === 'enterprise'" />
    </template>
  </HubLayout>
</template>

<script setup lang="ts">
import { defineAsyncComponent } from 'vue'
import HubLayout, { type HubTab } from '../components/HubLayout.vue'

const SubagentsView = defineAsyncComponent(() => import('./SubagentsView.vue'))
const RunsTraceView = defineAsyncComponent(() => import('./RunsTraceView.vue'))
const CronView = defineAsyncComponent(() => import('./CronView.vue'))
const ChannelsView = defineAsyncComponent(() => import('./ChannelsView.vue'))
const EnterpriseConnectView = defineAsyncComponent(() => import('./EnterpriseConnectView.vue'))

const tabs: HubTab[] = [
  { key: 'tasks', label: '后台任务' },
  { key: 'runs', label: '运行追踪' },
  { key: 'cron', label: '定时任务' },
  { key: 'channels', label: '办公渠道' },
  { key: 'enterprise', label: '企业系统接入' },
]
</script>
