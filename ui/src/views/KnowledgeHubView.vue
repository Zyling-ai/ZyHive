<template>
  <HubLayout
    title="企业知识"
    subtitle="公司规章制度、产品资料共享空间与岗位标准化 SOP 技能库"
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
  { key: 'projects', label: '共享知识与项目' },
  { key: 'skills', label: '岗位 SOP 技能库' },
]
</script>
