import { createRouter, createWebHistory } from 'vue-router'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/LoginView.vue'),
    },

    // ── 5 Primary Converged Workbenches ──────────────────────────
    {
      path: '/',
      name: 'workspace',
      component: () => import('../views/WorkspaceHubView.vue'),
      meta: { requiresAuth: true, nav: '/' },
    },
    {
      path: '/team',
      name: 'team-hub',
      component: () => import('../views/TeamHubView.vue'),
      meta: { requiresAuth: true, nav: '/team' },
    },
    {
      path: '/automation',
      name: 'automation-hub',
      component: () => import('../views/AutomationHubView.vue'),
      meta: { requiresAuth: true, nav: '/automation' },
    },
    {
      path: '/knowledge',
      name: 'knowledge-hub',
      component: () => import('../views/KnowledgeHubView.vue'),
      meta: { requiresAuth: true, nav: '/knowledge' },
    },
    {
      path: '/settings',
      name: 'settings-hub',
      component: () => import('../views/SettingsHubView.vue'),
      meta: { requiresAuth: true, nav: '/settings' },
    },

    // ── Agent Deep-Link Detail & Create Views ────────────────────
    {
      path: '/agents/new',
      name: 'agent-create',
      component: () => import('../views/AgentCreateView.vue'),
      meta: { requiresAuth: true, nav: '/team' },
    },
    {
      path: '/agents/:id',
      name: 'agent-detail',
      component: () => import('../views/AgentDetailView.vue'),
      meta: { requiresAuth: true, nav: '/team' },
    },

    // ── Public Web Chat (no auth) ────────────────────────────────
    {
      path: '/chat/:agentId/:channelId',
      name: 'public-chat',
      component: () => import('../views/PublicChatView.vue'),
      meta: { public: true },
    },
    {
      path: '/chat/:agentId',
      name: 'public-chat-legacy',
      component: () => import('../views/PublicChatView.vue'),
      meta: { public: true },
    },

    // ── Legacy URL Compatibility Redirects ───────────────────────
    { path: '/dashboard', redirect: { path: '/', query: { tab: 'overview' } } },
    { path: '/chats', redirect: { path: '/', query: { tab: 'history' } } },
    { path: '/agents', redirect: { path: '/team', query: { tab: 'members' } } },
    { path: '/goals', redirect: { path: '/team', query: { tab: 'goals' } } },
    { path: '/tasks', redirect: { path: '/automation', query: { tab: 'tasks' } } },
    { path: '/cron', redirect: { path: '/automation', query: { tab: 'cron' } } },
    { path: '/config/channels', redirect: { path: '/automation', query: { tab: 'channels' } } },
    { path: '/enterprise', redirect: { path: '/automation', query: { tab: 'enterprise' } } },
    { path: '/connectors', redirect: { path: '/automation', query: { tab: 'enterprise' } } },
    { path: '/projects', redirect: { path: '/knowledge', query: { tab: 'projects' } } },
    { path: '/skills', redirect: { path: '/knowledge', query: { tab: 'skills' } } },
    { path: '/config/skills', redirect: { path: '/knowledge', query: { tab: 'skills' } } },
    { path: '/config', redirect: { path: '/settings', query: { tab: 'models' } } },
    { path: '/config/models', redirect: { path: '/settings', query: { tab: 'models' } } },
    { path: '/config/tools', redirect: { path: '/settings', query: { tab: 'tools' } } },
    { path: '/usage', redirect: { path: '/settings', query: { tab: 'usage' } } },
    { path: '/traces', redirect: { path: '/settings', query: { tab: 'traces' } } },
    { path: '/runs', redirect: { path: '/automation', query: { tab: 'runs' } } },
    { path: '/tool-audit', redirect: { path: '/settings', query: { tab: 'audit' } } },
    { path: '/logs', redirect: { path: '/settings', query: { tab: 'logs' } } },
  ],
})

router.beforeEach((to) => {
  if (to.meta.requiresAuth) {
    const token = localStorage.getItem('aipanel_token')
    if (!token && to.name !== 'login') {
      return { name: 'login', query: { redirect: to.fullPath } }
    }
  }
  return true
})

export default router
