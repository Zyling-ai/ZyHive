import { createRouter, createWebHistory } from 'vue-router'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/LoginView.vue')
    },
    {
      path: '/',
      name: 'chat-home',
      component: () => import('../views/ChatHomeView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/dashboard',
      name: 'dashboard',
      component: () => import('../views/DashboardView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/agents',
      name: 'agents',
      component: () => import('../views/AgentsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/agents/new',
      name: 'agent-create',
      component: () => import('../views/AgentCreateView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/agents/:id',
      name: 'agent-detail',
      component: () => import('../views/AgentDetailView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/config/models',
      name: 'models',
      component: () => import('../views/ModelsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/config/channels',
      name: 'channels',
      component: () => import('../views/ChannelsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/config/tools',
      name: 'tools',
      component: () => import('../views/ToolsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/skills',
      name: 'skills',
      component: () => import('../views/SkillsView.vue'),
      meta: { requiresAuth: true }
    },
    // Legacy redirect
    {
      path: '/config/skills',
      redirect: '/skills'
    },
    {
      path: '/chats',
      name: 'chats',
      component: () => import('../views/ChatsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/goals',
      name: 'goals',
      component: () => import('../views/GoalsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/cron',
      name: 'cron',
      component: () => import('../views/CronView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/tasks',
      name: 'tasks',
      component: () => import('../views/SubagentsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/logs',
      name: 'logs',
      component: () => import('../views/LogsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/usage',
      name: 'usage',
      component: () => import('../views/UsageView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/tool-audit',
      name: 'tool-audit',
      component: () => import('../views/ToolAuditView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/settings',
      name: 'settings',
      component: () => import('../views/SettingsView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/team',
      name: 'team',
      component: () => import('../views/TeamView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/projects',
      name: 'projects',
      component: () => import('../views/ProjectsView.vue'),
      meta: { requiresAuth: true }
    },
    // Public chat page (web channel — no auth required)
    {
      path: '/chat/:agentId/:channelId',
      name: 'public-chat',
      component: () => import('../views/PublicChatView.vue'),
      meta: { public: true }
    },
    // Legacy: no channelId — redirects to same page; PublicChatView auto-resolves first channel
    {
      path: '/chat/:agentId',
      name: 'public-chat-legacy',
      component: () => import('../views/PublicChatView.vue'),
      meta: { public: true }
    },
    // Legacy redirect
    {
      path: '/config',
      redirect: '/config/models'
    },
    // ── aiteam (experimental) ─────────────────────────────────────
    {
      path: '/aiteam',
      name: 'aiteam-dashboard',
      component: () => import('../views/AiteamDashboardView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/aiteam/wallet',
      name: 'aiteam-wallet',
      component: () => import('../views/AiteamWalletView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/aiteam/fx',
      name: 'aiteam-fx',
      component: () => import('../views/AiteamFXView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/aiteam/guard',
      name: 'aiteam-guard',
      component: () => import('../views/AiteamGuardView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/aiteam/judge',
      name: 'aiteam-judge',
      component: () => import('../views/AiteamJudgeView.vue'),
      meta: { requiresAuth: true }
    },
    {
      path: '/aiteam/payroll',
      name: 'aiteam-payroll',
      component: () => import('../views/AiteamPayrollView.vue'),
      meta: { requiresAuth: true }
    }
  ]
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
