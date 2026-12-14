import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { adminApi, isApiError, session } from '@/api'
import type { AdminLoginInput, AdminMe } from '@/api/types'
import { hasPermission } from '@/utils/permission'
import { teardownSharedCaches } from '@/services/sessionTeardown'

/** Administrator session. The CSRF token lives in memory only. */
export const useAuthStore = defineStore('auth', () => {
  const me = ref<AdminMe | null>(null)
  const checked = ref(false)
  let pending: Promise<AdminMe | null> | null = null

  const permissions = computed<string[]>(() => me.value?.permissions ?? [])
  const isSuper = computed(() => permissions.value.includes('*'))

  function apply(v: AdminMe) {
    me.value = v
    session.adminCsrf = v.csrf_token
  }

  function clear() {
    me.value = null
    session.adminCsrf = ''
  }

  /** Loads the current admin from the session cookie; resolves null when signed out. */
  async function fetchMe(force = false): Promise<AdminMe | null> {
    if (checked.value && !force) return me.value
    if (!pending) {
      pending = adminApi
        .get<AdminMe>('/auth/me', undefined, { silent401: true })
        .then((v) => {
          apply(v)
          return v
        })
        .catch((e: unknown) => {
          if (isApiError(e) && e.status === 401) {
            clear()
            return null
          }
          throw e
        })
        .finally(() => {
          checked.value = true
          pending = null
        })
    }
    return pending
  }

  async function login(input: AdminLoginInput): Promise<AdminMe> {
    const v = await adminApi.post<AdminMe>('/auth/login', input, { silent401: true })
    apply(v)
    checked.value = true
    return v
  }

  async function logout(): Promise<void> {
    try {
      await adminApi.post('/auth/logout', {}, { silent401: true })
    } finally {
      clear()
      teardownSharedCaches()
    }
  }

  function can(perm: string | undefined | null): boolean {
    if (!perm) return true
    return hasPermission(permissions.value, perm)
  }

  /** Takes the session the shared login page signed in. */
  function adopt(v: AdminMe) {
    apply(v)
    checked.value = true
  }

  return { me, checked, permissions, isSuper, fetchMe, login, adopt, logout, clear, can }
})
