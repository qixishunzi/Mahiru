import { createClient, type ApiError } from './client'

export * from './client'

/**
 * Session tokens kept in memory only. They are refreshed from
 * `/admin/auth/me` and `/user/me` on reload (cookies are HttpOnly).
 */
export const session = {
  adminCsrf: '' as string,
  userCsrf: '' as string,
}

type Handler = (err: ApiError) => void
const unauthorizedHandlers: Record<'admin' | 'user', Handler[]> = { admin: [], user: [] }

/** Registers a handler invoked when a request of the given realm returns 401. */
export function onUnauthorized(realm: 'admin' | 'user', h: Handler): () => void {
  unauthorizedHandlers[realm].push(h)
  return () => {
    unauthorizedHandlers[realm] = unauthorizedHandlers[realm].filter((x) => x !== h)
  }
}

/** Admin API: `/api/v1/admin`. */
export const adminApi = createClient({
  baseUrl: '/api/v1/admin',
  csrfToken: () => session.adminCsrf,
  onUnauthorized: (e) => unauthorizedHandlers.admin.forEach((h) => h(e)),
  onCsrfExpired: async () => {
    try {
      const { useAuthStore } = await import('@/stores/auth')
      return !!(await useAuthStore().fetchMe(true))
    } catch {
      return false
    }
  },
})

/** User center API: `/api/v1/user`. */
export const userApi = createClient({
  baseUrl: '/api/v1/user',
  csrfToken: () => session.userCsrf,
  onUnauthorized: (e) => unauthorizedHandlers.user.forEach((h) => h(e)),
  onCsrfExpired: async () => {
    try {
      const { useUserAuthStore } = await import('@/stores/userAuth')
      return !!(await useUserAuthStore().fetchMe(true))
    } catch {
      return false
    }
  },
})

/** Public API: `/api/v1` (system info, setup, login endpoints). */
export const publicApi = createClient({
  baseUrl: '/api/v1',
  // Login endpoints are unauthenticated; logout is sent through the realm clients.
  csrfToken: () => session.adminCsrf || session.userCsrf,
})
