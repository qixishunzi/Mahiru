import type { Pinia } from 'pinia'
import { adminEventStream } from '@/composables/useEventStream'
import { useAuthStore } from '@/stores/auth'
import { useCapabilityStore } from '@/stores/capabilities'
import { useMetaStore } from '@/stores/meta'
import { useRefStore } from '@/stores/refs'
import { useUserAuthStore } from '@/stores/userAuth'

/**
 * Clears cached admin/resource metadata, reference labels, capability
 * registries, and closes the live admin SSE connection on logout or 401.
 */
export function teardownSharedCaches(pinia?: Pinia) {
  useRefStore(pinia).invalidate()
  useMetaStore(pinia).reset()
  useCapabilityStore(pinia).reset()
  adminEventStream().close()
}

export function teardownAdminSession(pinia?: Pinia) {
  useAuthStore(pinia).clear()
  teardownSharedCaches(pinia)
}

export function teardownUserSession(pinia?: Pinia) {
  useUserAuthStore(pinia).clear()
  teardownSharedCaches(pinia)
}
