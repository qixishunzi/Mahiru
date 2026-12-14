import { createRouter, createWebHistory } from 'vue-router'
import { useSystemStore } from '@/stores/system'
import { useAuthStore } from '@/stores/auth'
import { useUserAuthStore } from '@/stores/userAuth'
import { landingRoute, permittedFallback } from '@/layouts/nav'
import { routes } from './routes'

export const router = createRouter({
  history: createWebHistory('/'),
  routes,
  scrollBehavior(to, from, saved) {
    if (saved) return saved
    if (to.hash) return { el: to.hash }
    // opening a drawer / switching a view only changes the query
    if (to.path === from.path) return false
    return { top: 0 }
  },
})

router.beforeEach(async (to) => {
  const system = useSystemStore()
  let initialized = true
  try {
    const info = await system.load()
    initialized = info.initialized
  } catch {
    // The panel is unreachable; let the page render its own error state.
  }
  if (!initialized && to.name !== 'setup') return { name: 'setup' }
  if (initialized && to.name === 'setup') return { name: 'user-login' }

  const realm = to.matched.find((r) => r.meta.realm && r.meta.realm !== 'public')?.meta.realm
  if (realm === 'admin') {
    const auth = useAuthStore()
    const me = await auth.fetchMe().catch(() => null)
    if (!me) return { name: 'user-login', query: { redirect: to.fullPath } }
    // a section opened on a tab this admin cannot see lands on one they can
    const name = typeof to.name === 'string' ? to.name : null
    const fallback = permittedFallback(name, auth.permissions)
    if (fallback) return { name: fallback }
    // the default landing page falls back to the first section this admin can open
    if (name === 'dashboard') {
      const landing = landingRoute(auth.permissions)
      if (landing && landing !== name) return { name: landing }
    }
  } else if (realm === 'user') {
    const ua = useUserAuthStore()
    const u = await ua.fetchMe().catch(() => null)
    if (!u) return { name: 'user-login', query: { redirect: to.fullPath } }
  } else if (to.name === 'user-login' && !to.query.switch) {
    const redirect = typeof to.query.redirect === 'string' ? to.query.redirect : ''
    if (redirect.startsWith('/admin')) {
      const auth = useAuthStore()
      const me = await auth.fetchMe().catch(() => null)
      if (me) return redirect
    } else if (redirect.startsWith('/user')) {
      const ua = useUserAuthStore()
      const u = await ua.fetchMe().catch(() => null)
      if (u) return redirect
    } else {
      const auth = useAuthStore()
      const me = await auth.fetchMe().catch(() => null)
      if (me) {
        const landing = landingRoute(auth.permissions)
        return { name: landing || 'dashboard' }
      }
      const ua = useUserAuthStore()
      const u = await ua.fetchMe().catch(() => null)
      if (u) return { name: 'user-home' }
    }
  }
  return true
})

// A stale chunk after a redeploy: reload once to fetch the new index.html.
router.onError((err, to) => {
  const msg = err instanceof Error ? err.message : String(err)
  if (/Failed to fetch dynamically imported module|Importing a module script failed/i.test(msg)) {
    const key = 'mahiru.chunk-reload'
    try {
      if (sessionStorage.getItem(key) !== to.fullPath) {
        sessionStorage.setItem(key, to.fullPath)
        window.location.assign(to.fullPath)
      }
    } catch {
      window.location.assign(to.fullPath)
    }
  }
})
