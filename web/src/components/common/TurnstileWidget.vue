<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { publicApi } from '@/api'

// Cloudflare Turnstile on the login pages, when the panel has keys for it
// (系统 → 站点设置 → 验证). Emits the token to send with the login; reset()
// asks for a fresh one (a token works once).
const emit = defineEmits<{ token: [string]; enabled: [boolean] }>()

interface TurnstileApi {
  render: (el: HTMLElement, opts: Record<string, unknown>) => string
  reset: (id?: string) => void
  remove: (id: string) => void
}
declare global {
  interface Window {
    turnstile?: TurnstileApi
  }
}

const box = ref<HTMLElement | null>(null)
const enabled = ref(false)
let widgetId = ''
const SCRIPT = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'

function loadScript(): Promise<void> {
  if (window.turnstile) return Promise.resolve()
  return new Promise((resolve, reject) => {
    let s = document.querySelector<HTMLScriptElement>(`script[src="${SCRIPT}"]`)
    if (!s) {
      s = document.createElement('script')
      s.src = SCRIPT
      s.async = true
      document.head.appendChild(s)
    }
    s.addEventListener('load', () => resolve())
    s.addEventListener('error', () => reject(new Error('Turnstile did not load')))
  })
}

onMounted(async () => {
  try {
    const cfg = await publicApi.get<{ enabled: boolean; site_key?: string }>('/captcha/config')
    enabled.value = !!cfg.enabled && !!cfg.site_key
    emit('enabled', enabled.value)
    if (!enabled.value) return
    await loadScript()
    if (!box.value || !window.turnstile) return
    widgetId = window.turnstile.render(box.value, {
      sitekey: cfg.site_key,
      callback: (token: string) => emit('token', token),
      'expired-callback': () => emit('token', ''),
      'error-callback': () => emit('token', ''),
    })
  } catch {
    // no widget: the login then fails with captcha_failed and says so
  }
})
onBeforeUnmount(() => {
  if (widgetId && window.turnstile) window.turnstile.remove(widgetId)
})

function reset() {
  emit('token', '')
  if (widgetId && window.turnstile) window.turnstile.reset(widgetId)
}
defineExpose({ reset })
</script>

<template>
  <div v-show="enabled" ref="box" class="mb-4 flex justify-center" />
</template>
