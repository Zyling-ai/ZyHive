<template>
  <HubLayout
    title="自动化"
    subtitle="后台任务调度、定时任务与外部消息渠道"
    :tabs="tabs"
    default-tab="tasks"
  >
    <template #default="{ activeTab }">
      <SubagentsView v-if="activeTab === 'tasks'" />
      <CronView v-else-if="activeTab === 'cron'" />
      <ChannelsView v-else-if="activeTab === 'channels'" />
    </template>
  </HubLayout>
</template>

<script setup lang="ts">
import { defineAsyncComponent } from 'vue'
import HubLayout, { type HubTab } from '../components/HubLayout.vue'

const SubagentsView = defineAsyncComponent(() => import('./SubagentsView.vue'))
const CronView = defineAsyncComponent(() => import('./CronView.vue'))
const ChannelsView = defineAsyncComponent(() => import('./ChannelsView.vue'))

const tabs: HubTab[] = [
  { key: 'tasks', label: '后台任务' },
  { key: 'cron', label: '定时任务' },
  { key: 'channels', label: '消息渠道' },
]
</script>
