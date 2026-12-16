import { defineStore } from 'pinia'
import { ref } from 'vue'
import { publicApi } from '@/api'
import type { SystemInfo } from '@/api/types'
import { applyDefaultLocale } from '@/i18n'

export const useSystemStore = defineStore('system', () => {
  const info = ref<SystemInfo | null>(null)
  let pending: Promise<SystemInfo> | null = null

  async function load(force = false): Promise<SystemInfo> {
    if (info.value && !force) return info.value
    if (!pending || force) {
      pending = publicApi
        .get<SystemInfo>('/system/info')
        .then(async (v) => {
          info.value = v
          if (v.name && typeof document !== 'undefined') document.title = v.name
          await applyDefaultLocale(v.default_locale).catch(() => undefined)
          return v
        })
        .finally(() => {
          pending = null
        })
    }
    return pending
  }

  function markInitialized() {
    if (info.value) info.value = { ...info.value, initialized: true }
  }

  return { info, load, markInitialized }
})
