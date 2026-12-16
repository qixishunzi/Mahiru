<script lang="ts">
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

const SCRIPT = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
let scriptPromise: Promise<void> | null = null

function loadTurnstileScript(): Promise<void> {
  if (typeof window !== 'undefined' && window.turnstile) return Promise.resolve()
  if (scriptPromise) return scriptPromise
  scriptPromise = new Promise<void>((resolve, reject) => {
    document.querySelectorAll<HTMLScriptElement>(`script[src="${SCRIPT}"]`).forEach((el) => el.remove())
    const s = document.createElement('script')
    s.src = SCRIPT
    s.async = true
    s.addEventListener(
      'load',
      () => {
        if (window.turnstile) resolve()
        else {
          s.remove()
          scriptPromise = null
          reject(new Error('Turnstile did not initialize'))
        }
      },
      { once: true },
    )
    s.addEventListener(
      'error',
      () => {
        s.remove()
        scriptPromise = null
        reject(new Error('Turnstile did not load'))
      },
      { once: true },
    )
    document.head.appendChild(s)
  })
  return scriptPromise
}
</script>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton } from 'naive-ui'
import { publicApi } from '@/api'

// Cloudflare Turnstile on the login pages, when the panel has keys for it
// (系统 → 站点设置 → 验证). Emits the token to send with the login; reset()
// asks for a fresh one (a token works once).
const emit = defineEmits<{ token: [string]; enabled: [boolean] }>()
const { t } = useI18n()

const box = ref<HTMLElement | null>(null)
const enabled = ref(false)
const siteKey = ref('')
const loadError = ref(false)
const loading = ref(false)
let widgetId = ''
let mounted = true

async function mountWidget() {
  loadError.value = false
  loading.value = true
  try {
    if (!siteKey.value) {
      const cfg = await publicApi.get<{ enabled: boolean; site_key?: string }>('/captcha/config')
      if (!mounted) return
      enabled.value = !!cfg.enabled && !!cfg.site_key
      siteKey.value = cfg.site_key ?? ''
      emit('enabled', enabled.value)
      if (!enabled.value) return
    }
    await Promise.all([loadTurnstileScript(), nextTick()])
    if (!mounted || !box.value || !window.turnstile) return
    if (widgetId) {
      try {
        window.turnstile.remove(widgetId)
      } catch {
        // widget already removed
      }
      widgetId = ''
    }
    widgetId = window.turnstile.render(box.value, {
      sitekey: siteKey.value,
      callback: (token: string) => emit('token', token),
      'expired-callback': () => emit('token', ''),
      'error-callback': () => emit('token', ''),
    })
  } catch {
    if (!mounted) return
    if (enabled.value) loadError.value = true
  } finally {
    if (mounted) loading.value = false
  }
}

onMounted(() => {
  void mountWidget()
})
onBeforeUnmount(() => {
  mounted = false
  if (widgetId && window.turnstile) window.turnstile.remove(widgetId)
})

function reset() {
  emit('token', '')
  if (widgetId && window.turnstile) window.turnstile.reset(widgetId)
}
defineExpose({ reset })
</script>

<template>
  <div v-if="enabled" class="mb-4">
    <NAlert v-if="loadError" type="error" :show-icon="false">
      <div class="flex items-center justify-between gap-2">
        <span class="text-[12.5px]">{{ t('auth.captchaLoadFailed') }}</span>
        <NButton size="tiny" secondary :loading="loading" @click="mountWidget">{{ t('common.retry') }}</NButton>
      </div>
    </NAlert>
    <div v-show="!loadError" ref="box" class="flex justify-center" />
  </div>
</template>
