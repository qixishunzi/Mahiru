import { computed, type WritableComputedRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'

/**
 * A string query parameter as a writable ref (e.g. the active tab), so tabs
 * and filters survive reloads and can be linked to. Writing the default
 * removes the parameter.
 */
export function useQueryParam(name: string, fallback: string): WritableComputedRef<string> {
  const route = useRoute()
  const router = useRouter()
  return computed({
    get: () => {
      const v = route.query[name]
      return typeof v === 'string' && v ? v : fallback
    },
    set: (v: string) => {
      const query = { ...route.query }
      if (!v || v === fallback) delete query[name]
      else query[name] = v
      void router.replace({ query })
    },
  })
}
