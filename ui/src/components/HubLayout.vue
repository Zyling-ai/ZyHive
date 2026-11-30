<template>
  <div class="hub-layout" :class="{ 'hub-full-bleed': fullBleed }">
    <div class="hub-header">
      <div class="hub-title-group">
        <h2 class="hub-title">{{ title }}</h2>
        <span v-if="subtitle" class="hub-subtitle">{{ subtitle }}</span>
      </div>
      <div class="hub-tabs" role="tablist" :aria-label="title">
        <button
          v-for="t in tabs"
          :key="t.key"
          type="button"
          role="tab"
          :aria-selected="activeTab === t.key"
          class="hub-tab"
          :class="{ active: activeTab === t.key }"
          @click="selectTab(t.key)"
        >
          <span>{{ t.label }}</span>
          <span v-if="t.badge" class="hub-tab-badge">{{ t.badge }}</span>
        </button>
      </div>
    </div>
    <div class="hub-body" :class="{ 'hub-body-bleed': fullBleed }">
      <slot :active-tab="activeTab" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

export interface HubTab {
  key: string
  label: string
  badge?: string | number
}

const props = defineProps<{
  title: string
  subtitle?: string
  tabs: HubTab[]
  defaultTab?: string
  fullBleed?: boolean
}>()

const route = useRoute()
const router = useRouter()

const fallbackTab = computed(() => props.defaultTab || props.tabs[0]?.key || '')

const activeTab = computed(() => {
  const q = typeof route.query.tab === 'string' ? route.query.tab : ''
  if (q && props.tabs.some(t => t.key === q)) return q
  return fallbackTab.value
})

function selectTab(key: string) {
  if (key === activeTab.value) return
  const nextQuery = { ...route.query }
  if (key === fallbackTab.value) {
    delete nextQuery.tab
  } else {
    nextQuery.tab = key
  }
  router.replace({ path: route.path, query: nextQuery })
}

watch(() => route.query.tab, () => {
  // reactive via activeTab computed
})
</script>

<style scoped>
.hub-layout {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  overflow: hidden;
  background: #fafafa;
}

.hub-full-bleed {
  height: 100%;
  overflow: hidden;
  background: #fff;
}

.hub-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
  padding: 12px 20px;
  background: #ffffff;
  border-bottom: 1px solid #e4e4e7;
  flex-shrink: 0;
}

.hub-title-group {
  display: flex;
  align-items: baseline;
  gap: 10px;
}

.hub-title {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  color: #18181b;
  letter-spacing: -0.01em;
}

.hub-subtitle {
  font-size: 12px;
  color: #71717a;
}

.hub-tabs {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px;
  background: #f4f4f5;
  border-radius: 8px;
  max-width: 100%;
  overflow-x: auto;
}

.hub-tab {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: #52525b;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: background 0.15s, color 0.15s, box-shadow 0.15s;
}

.hub-tab:hover {
  color: #18181b;
}

.hub-tab.active {
  background: #ffffff;
  color: #18181b;
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.06);
}

.hub-tab-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: #18181b;
  color: #fff;
  font-size: 11px;
  font-weight: 600;
}

.hub-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 18px 20px;
}

.hub-body-bleed {
  padding: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

@media (max-width: 768px) {
  .hub-header {
    padding: 10px 12px;
    gap: 8px;
  }
  .hub-subtitle {
    display: none;
  }
  .hub-body {
    padding: 12px;
  }
  .hub-body-bleed {
    padding: 0;
  }
}
</style>
