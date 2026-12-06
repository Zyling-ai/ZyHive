import { beforeEach, describe, expect, it } from 'vitest'
import router from './index'

describe('converged 5-workbench router and auth guard', () => {
  beforeEach(async () => {
    localStorage.clear()
    await router.push('/login')
    await router.isReady()
  })

  it('redirects unauthenticated navigation to /login with redirect query', async () => {
    await router.push('/team?tab=goals')
    expect(router.currentRoute.value.name).toBe('login')
    expect(router.currentRoute.value.query.redirect).toBe('/team?tab=goals')
  })

  it('allows public web chat routes without a token', async () => {
    await router.push('/chat/main/web-1')
    expect(router.currentRoute.value.name).toBe('public-chat')
  })

  it('redirects legacy URLs to converged workbench hubs when authenticated', async () => {
    localStorage.setItem('aipanel_token', 'test-token')

    const cases: Array<[string, string, string]> = [
      ['/agents', '/team', 'members'],
      ['/goals', '/team', 'goals'],
      ['/cron', '/automation', 'cron'],
      ['/tasks', '/automation', 'tasks'],
      ['/projects', '/knowledge', 'projects'],
      ['/skills', '/knowledge', 'skills'],
      ['/config/models', '/settings', 'models'],
      ['/usage', '/settings', 'usage'],
      ['/traces', '/settings', 'traces'],
      ['/runs', '/automation', 'runs'],
      ['/enterprise', '/automation', 'enterprise'],
      ['/connectors', '/automation', 'enterprise'],
      ['/tool-audit', '/settings', 'audit'],
      ['/logs', '/settings', 'logs'],
      ['/dashboard', '/', 'overview'],
      ['/chats', '/', 'history'],
    ]

    for (const [legacy, expectedPath, expectedTab] of cases) {
      await router.push(legacy)
      expect(router.currentRoute.value.path).toBe(expectedPath)
      expect(router.currentRoute.value.query.tab).toBe(expectedTab)
    }
  })

  it('has no experimental aiteam routes registered', () => {
    const paths = router.getRoutes().map(r => r.path)
    expect(paths.some(p => p.includes('aiteam'))).toBe(false)
  })
})
