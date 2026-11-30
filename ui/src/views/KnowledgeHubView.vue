<template>
  <HubLayout
    title="知识"
    subtitle="团队共享项目工作区与可复用 Agent 技能库"
    :tabs="tabs"
    default-tab="projects"
  >
    <template #default="{ activeTab }">
      <ProjectsView v-if="activeTab === 'projects'" />
      <SkillsView v-else-if="activeTab === 'skills'" />
    </template>
  </HubLayout>
</template>

<script setup lang="ts">
import { defineAsyncComponent } from 'vue'
import HubLayout, { type HubTab } from '../components/HubLayout.vue'

const ProjectsView = defineAsyncComponent(() => import('./ProjectsView.vue'))
const SkillsView = defineAsyncComponent(() => import('./SkillsView.vue'))

const tabs: HubTab[] = [
  { key: 'projects', label: '共享项目' },
  { key: 'skills', label: '技能库' },
]
</script>
