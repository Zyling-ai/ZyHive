<template>
  <HubLayout
    title="工作台"
    subtitle="与 AI 团队实时协作、查看对话历史与运行概览"
    :tabs="tabs"
    default-tab="chat"
    :full-bleed="isFullBleed"
  >
    <template #default="{ activeTab }">
      <ChatHomeView v-if="activeTab === 'chat'" />
      <div v-else class="workspace-scroll-pane">
        <ChatsView v-if="activeTab === 'history'" />
        <DashboardView v-else-if="activeTab === 'overview'" />
      </div>
    </template>
  </HubLayout>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import { useRoute } from 'vue-router'
import HubLayout, { type HubTab } from '../components/HubLayout.vue'
import ChatHomeView from './ChatHomeView.vue'

const ChatsView = defineAsyncComponent(() => import('./ChatsView.vue'))
const DashboardView = defineAsyncComponent(() => import('./DashboardView.vue'))

const route = useRoute()

const tabs: HubTab[] = [
  { key: 'chat', label: '对话' },
  { key: 'history', label: '全部对话' },
  { key: 'overview', label: '运行概览' },
]

const isFullBleed = computed(() => {
  const q = typeof route.query.tab === 'string' ? route.query.tab : ''
  return !q || q === 'chat'
})
</script>

<style scoped>
.workspace-scroll-pane {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 18px 20px;
}
</style>
