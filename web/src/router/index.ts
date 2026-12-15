import { createRouter, createWebHistory } from 'vue-router'
import { useSystemStore } from '@/stores/system'
import { useAuthStore } from '@/stores/auth'
import { useUserAuthStore } from '@/stores/userAuth'
import { useMetaStore } from '@/stores/meta'
import { routes } from './routes'

// Loaded lazily so public/user routes never pull admin sidebar icons into the entry chunk.
const loadNav = () => import('@/layouts/nav')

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
  const realm = to.matched.find((r) => r.meta.realm && r.meta.realm !== 'public')?.meta.realm
  const isLoginCheck = to.name === 'user-login' && !to.query.switch
  const redirect = isLoginCheck && typeof to.query.redirect === 'string' ? to.query.redirect : ''

  // Start system info concurrently with the active realm's session check to
  // eliminate the serial /system/info -> /auth/me startup waterfall.
  const sysPromise = system
    .load()
    .then((info) => info.initialized)
    .catch(() => true) // The panel is unreachable; let the page render its own error state.

  if (realm === 'admin') {
    const auth = useAuthStore()
    const [initialized, me, nav] = await Promise.all([sysPromise, auth.fetchMe().catch(() => null), loadNav()])
    if (!initialized) return { name: 'setup' }
    if (!me) return { name: 'user-login', query: { redirect: to.fullPath } }
    // Preload resource metadata in parallel with the lazy admin page chunk.
    void useMetaStore()
      .load()
      .catch(() => undefined)
    // a section opened on a tab this admin cannot see lands on one they can
    const name = typeof to.name === 'string' ? to.name : null
    const fallback = nav.permittedFallback(name, auth.permissions)
    if (fallback) return { name: fallback }
    // the default landing page falls back to the first section this admin can open
    if (name === 'dashboard') {
      const landing = nav.landingRoute(auth.permissions)
      if (landing && landing !== name) return { name: landing }
    }
    return true
  }

  if (realm === 'user') {
    const ua = useUserAuthStore()
    const [initialized, u] = await Promise.all([sysPromise, ua.fetchMe().catch(() => null)])
    if (!initialized) return { name: 'setup' }
    if (!u) return { name: 'user-login', query: { redirect: to.fullPath } }
    return true
  }

  if (isLoginCheck) {
    if (redirect.startsWith('/admin')) {
      const auth = useAuthStore()
      const [initialized, me] = await Promise.all([sysPromise, auth.fetchMe().catch(() => null)])
      if (!initialized) return { name: 'setup' }
      if (me) {
        void useMetaStore()
          .load()
          .catch(() => undefined)
        return redirect
      }
      return true
    }
    if (redirect.startsWith('/user')) {
      const ua = useUserAuthStore()
      const [initialized, u] = await Promise.all([sysPromise, ua.fetchMe().catch(() => null)])
      if (!initialized) return { name: 'setup' }
      if (u) return redirect
      return true
    }
    const auth = useAuthStore()
    const ua = useUserAuthStore()
    const [initialized, me, u] = await Promise.all([
      sysPromise,
      auth.fetchMe().catch(() => null),
      ua.fetchMe().catch(() => null),
    ])
    if (!initialized) return { name: 'setup' }
    if (me) {
      void useMetaStore()
        .load()
        .catch(() => undefined)
      const { landingRoute } = await loadNav()
      const landing = landingRoute(auth.permissions)
      return { name: landing || 'dashboard' }
    }
    if (u) return { name: 'user-home' }
    return true
  }

  const initialized = await sysPromise
  if (!initialized && to.name !== 'setup') return { name: 'setup' }
  if (initialized && to.name === 'setup') return { name: 'user-login' }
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
