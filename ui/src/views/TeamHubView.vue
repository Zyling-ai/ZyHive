<template>
  <HubLayout
    title="数字团队"
    subtitle="管理部门数字员工、岗位安全权限、汇报协作图谱与业务目标"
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
  { key: 'members', label: '数字员工' },
  { key: 'network', label: '组织关系与通讯录' },
  { key: 'goals', label: '业务目标' },
]
</script>
