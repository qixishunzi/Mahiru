import { defineStore } from 'pinia'
import { ref } from 'vue'
import { adminApi } from '@/api'
import type { ResourceMeta } from '@/api/types'

/** Cached resource metadata from GET /meta/resources. */
export const useMetaStore = defineStore('meta', () => {
  const metas = ref<Record<string, ResourceMeta>>({})
  const loaded = ref(false)
  let pending: Promise<Record<string, ResourceMeta>> | null = null

  async function load(force = false): Promise<Record<string, ResourceMeta>> {
    if (loaded.value && !force) return metas.value
    if (!pending) {
      pending = adminApi
        .get<ResourceMeta[] | null>('/meta/resources')
        .then((list) => {
          const map: Record<string, ResourceMeta> = {}
          for (const m of list ?? []) {
            map[m.name] = { ...m, fields: m.fields ?? [], batch_actions: m.batch_actions ?? [] }
          }
          metas.value = map
          loaded.value = true
          return map
        })
        .finally(() => {
          pending = null
        })
    }
    return pending
  }

  async function get(name: string): Promise<ResourceMeta | null> {
    const all = await load()
    return all[name] ?? null
  }

  function peek(name: string): ResourceMeta | null {
    return metas.value[name] ?? null
  }

  function reset() {
    metas.value = {}
    loaded.value = false
  }

  return { metas, loaded, load, get, peek, reset }
})
