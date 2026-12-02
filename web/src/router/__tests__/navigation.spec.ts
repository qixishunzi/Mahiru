import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter, type RouteLocationRaw } from 'vue-router'
import { LEGACY_ROUTES, flat } from '../legacy'
import { routes } from '../routes'
import { adminNav, landingRoute, locateRoute, permittedFallback, tabRoutes, visibleSections } from '@/layouts/nav'

const router = createRouter({ history: createMemoryHistory(), routes })

/** Follows redirect records the way router.push does (resolve() alone stops at them). */
function land(raw: RouteLocationRaw | string) {
  let loc = router.resolve(raw)
  for (let i = 0; i < 5; i++) {
    const rec = loc.matched[loc.matched.length - 1]
    if (!rec?.redirect) break
    const next = typeof rec.redirect === 'function' ? rec.redirect(loc as never, loc as never) : rec.redirect
    loc = router.resolve(next as RouteLocationRaw)
  }
  return loc
}

const sample = (path: string) => `/admin/${path.replace(':id?', 'x_1').replace(':id', 'x_1')}`

describe('admin navigation', () => {
  // logs and traffic monitoring have their own entries; the sidebar stays short
  it('has at most twelve sidebar sections', () => {
    expect(adminNav.length).toBeLessThanOrEqual(12)
    expect(new Set(adminNav.map((s) => s.key)).size).toBe(adminNav.length)
  })

  it('every tab points to a registered route', () => {
    const names = new Set(router.getRoutes().map((r) => r.name).filter(Boolean))
    const missing = tabRoutes().filter((n) => !names.has(n))
    expect(missing).toEqual([])
    expect(new Set(tabRoutes()).size).toBe(tabRoutes().length)
  })

  it('tab routes declare their section and the same permissions as the nav', () => {
    for (const section of adminNav) {
      for (const tab of section.tabs) {
        const r = router.resolve({ name: tab.route })
        expect(r.meta.section, tab.route).toBe(section.key)
        expect(r.meta.perms, tab.route).toEqual(tab.perms)
      }
    }
  })

  it('locates detail pages under their section', () => {
    expect(locateRoute('chain-editor')?.section.key).toBe('forward')
    expect(locateRoute('sub-template-editor')?.section.key).toBe('subscriptions')
    expect(locateRoute('dns-providers')?.section.key).toBe('certificates')
    expect(locateRoute('speedtests')?.section.key).toBe('nodes')
    expect(locateRoute('profile')).toBeNull()
  })

  it('shows only sections with a permitted tab and links to the first one', () => {
    const v = visibleSections(['node_groups:read', 'nodes:read', 'settings:read'])
    expect(v.map((x) => x.section.key)).toEqual(['nodes', 'system'])
    expect(v[0]!.route).toBe('nodes')
    expect(visibleSections(['node_groups:read'])[0]!.route).toBe('node-groups')
    expect(visibleSections(['*']).length).toBe(adminNav.length)
    expect(visibleSections([])).toEqual([])
  })

  it('falls back to a permitted tab of the same section', () => {
    expect(permittedFallback('settings', ['tasks:read'])).toBe('tasks')
    expect(permittedFallback('settings', ['settings:read'])).toBeNull()
    expect(permittedFallback('settings', ['users:read'])).toBeNull()
    expect(permittedFallback('profile', [])).toBeNull()
  })

  it('lands on the overview, else on the first section the admin can open', () => {
    expect(landingRoute(['*'])).toBe('dashboard')
    expect(landingRoute(['traffic:read', 'users:read'])).toBe('traffic')
    expect(landingRoute(['users:read'])).toBe('users')
    expect(landingRoute([])).toBeNull()
  })
})

describe('legacy redirects', () => {
  it('every old path still matches a redirect', () => {
    for (const r of LEGACY_ROUTES) {
      const loc = router.resolve(sample(r.path))
      expect(loc.name, r.path).not.toBe('admin-not-found')
      expect(loc.matched[loc.matched.length - 1]?.redirect, r.path).toBeTruthy()
    }
  })

  it('every old path lands on an existing page', () => {
    for (const r of LEGACY_ROUTES) {
      const loc = land(sample(r.path))
      expect(typeof loc.name === 'string' && loc.name !== 'admin-not-found', r.path).toBe(true)
      expect(loc.matched.length, r.path).toBeGreaterThan(1)
    }
  })

  it.each([
    ['/admin/monitoring', 'servers', {}],
    ['/admin/servers/srv_1', 'servers', { server: 'srv_1' }],
    ['/admin/servers/srv_1?tab=metrics', 'servers', { server: 'srv_1' }],
    ['/admin/servers/srv_1?tab=logs', 'servers', { server: 'srv_1', stab: 'logs' }],
    ['/admin/servers/srv_1?tab=config', 'servers', { server: 'srv_1', stab: 'agent' }],
    ['/admin/inbounds', 'nodes', {}],
    ['/admin/inbounds/new?server_id=srv_1', 'nodes', { create: '1', server_id: 'srv_1' }],
    ['/admin/inbounds/inb_1/edit', 'nodes', { inbound: 'inb_1' }],
    ['/admin/speedtests', 'speedtests', {}],
    ['/admin/users/usr_1', 'users', { user: 'usr_1' }],
    ['/admin/users/usr_1?tab=ledger', 'users', { user: 'usr_1', utab: 'traffic' }],
    ['/admin/traffic?dim=user&id=usr_1', 'traffic', { dim: 'user', id: 'usr_1' }],
    ['/admin/dns', 'servers', {}],
    ['/admin/routing', 'servers', {}],
    ['/admin/routing/user-exits', 'user-exits', {}],
    ['/admin/dns?tab=providers', 'dns-providers', {}],
    ['/admin/notifications', 'alerts', { tab: 'channels' }],
    ['/admin/settings?tab=telegram', 'settings', { tab: 'telegram' }],
    ['/admin/tasks?server_id=srv_1', 'tasks', { server_id: 'srv_1' }],
    ['/admin/private-links?tab=peers', 'private-links', { tab: 'peers' }],
  ])('%s → %s', (from, name, query) => {
    const loc = land(from)
    expect(loc.name).toBe(name)
    expect(flat(loc.query)).toEqual(query)
  })

  it('keeps ids of editor pages', () => {
    const chain = land('/admin/chain-editor/chn_1')
    expect(chain.name).toBe('chain-editor')
    expect(chain.params.id).toBe('chn_1')
    expect(land('/admin/chain-editor').name).toBe('chain-editor')
    const tpl = land('/admin/subscription-templates/tpl_1')
    expect(tpl.name).toBe('sub-template-editor')
    expect(tpl.params.id).toBe('tpl_1')
    expect(tpl.path).toBe('/admin/subscriptions/templates/tpl_1')
  })

  it('does not shadow current pages', () => {
    for (const path of ['/admin/servers', '/admin/nodes', '/admin/users', '/admin/logs', '/admin/traffic-monitor', '/admin/plans', '/admin/system']) {
      const loc = router.resolve(path)
      expect(loc.matched[loc.matched.length - 1]?.redirect, path).toBeFalsy()
      expect(loc.name, path).not.toBe('admin-not-found')
    }
  })
})
