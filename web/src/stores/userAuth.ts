import { defineStore } from 'pinia'
import { ref } from 'vue'
import { isApiError, publicApi, session, userApi } from '@/api'
import type { UserSelf as User, UserLoginInput, UserMe, UserSelfPermissions } from '@/api/types'
import { teardownSharedCaches } from '@/services/sessionTeardown'

/** End-user session for the user center (cookie `mahiru_user`). */
export const useUserAuthStore = defineStore('userAuth', () => {
  const user = ref<User | null>(null)
  const checked = ref(false)
  const selfPerms = ref<UserSelfPermissions | null>(null)
  /** Traffic monitoring covers some of this user's nodes (shown as a notice). */
  const trafficMonitor = ref(false)
  const selfPermsError = ref(false)
  let pending: Promise<User | null> | null = null

  function apply(v: UserMe) {
    user.value = v.user
    if (typeof v.traffic_monitor === 'boolean') trafficMonitor.value = v.traffic_monitor
    session.userCsrf = v.csrf_token
  }

  function clear() {
    user.value = null
    selfPerms.value = null
    trafficMonitor.value = false
    selfPermsError.value = false
    session.userCsrf = ''
  }

  async function fetchMe(force = false): Promise<User | null> {
    if (checked.value && !force) return user.value
    if (!pending) {
      pending = userApi
        .get<UserMe>('/me', undefined, { silent401: true })
        .then((v) => {
          apply(v)
          return v.user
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

  /** Signs in; when the response does not carry `{user, csrf_token}`, `/me` is re-read. */
  async function login(input: UserLoginInput): Promise<User | null> {
    const v = await publicApi.post<Partial<UserMe> | null>('/user/auth/login', input, { silent401: true })
    if (v && v.user && v.csrf_token) {
      apply(v as UserMe)
      checked.value = true
      if (typeof v.traffic_monitor !== 'boolean') void fetchMe(true).catch(() => null)
      return v.user
    }
    return fetchMe(true)
  }


  async function logout(): Promise<void> {
    try {
      await userApi.post('/auth/logout', {}, { silent401: true })
    } catch {
      // session may already be expired; proceed with local teardown
    } finally {
      clear()
      teardownSharedCaches()
    }
  }

  /** Self-service permissions granted by the user's plans (forward rules, exits, external nodes). */
  async function loadSelfPermissions(): Promise<UserSelfPermissions | null> {
    try {
      selfPerms.value = await userApi.get<UserSelfPermissions>('/permissions')
      selfPermsError.value = false
    } catch {
      selfPerms.value = null
      selfPermsError.value = true
    }
    return selfPerms.value
  }

  /** Takes the session the shared login page signed in. */
  function adopt(v: UserMe) {
    apply(v)
    checked.value = true
    if (typeof v.traffic_monitor !== 'boolean') void fetchMe(true).catch(() => null)
  }

  /** Signs in from the Telegram Mini App with the launch data Telegram signed. */
  async function loginTelegram(initData: string): Promise<User | null> {
    await publicApi.post<unknown>('/user/auth/telegram', { init_data: initData }, { silent401: true })
    return fetchMe(true)
  }

  return { user, checked, selfPerms, selfPermsError, fetchMe, login, loginTelegram, adopt, logout, trafficMonitor, clear, loadSelfPermissions }
})
