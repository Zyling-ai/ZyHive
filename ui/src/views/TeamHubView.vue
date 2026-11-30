<template>
  <HubLayout
    title="团队"
    subtitle="管理 AI 成员、组织协作关系、通讯录与目标规划"
    :tabs="tabs"
    default-tab="members"
  >
    <template #default="{ activeTab }">
      <AgentsView v-if="activeTab === 'members'" />
      <TeamView v-else-if="activeTab === 'network'" />
      <GoalsView v-else-if="activeTab === 'goals'" />
    </template>
  </HubLayout>
</template>

<script setup lang="ts">
import { defineAsyncComponent } from 'vue'
import HubLayout, { type HubTab } from '../components/HubLayout.vue'

const AgentsView = defineAsyncComponent(() => import('./AgentsView.vue'))
const TeamView = defineAsyncComponent(() => import('./TeamView.vue'))
const GoalsView = defineAsyncComponent(() => import('./GoalsView.vue'))

const tabs: HubTab[] = [
  { key: 'members', label: 'AI 成员' },
  { key: 'network', label: '关系与通讯录' },
  { key: 'goals', label: '目标规划' },
]
</script>
