import { computed, type ComputedRef } from 'vue'
import { useAuthStore } from '@/stores/auth'

/** Reactive permission checks for the signed-in administrator. */
export function useCan() {
  const auth = useAuthStore()
  return {
    can: (perm: string | null | undefined) => auth.can(perm),
    canRead: (res: string) => auth.can(`${res}:read`),
    canWrite: (res: string) => auth.can(`${res}:write`),
  }
}

export function useCanRef(perm: string): ComputedRef<boolean> {
  const auth = useAuthStore()
  return computed(() => auth.can(perm))
}
