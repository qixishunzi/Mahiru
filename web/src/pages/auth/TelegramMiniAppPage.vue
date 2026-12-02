<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NButton, NSpin } from 'naive-ui'
import { isApiError } from '@/api/client'
import { useUserAuthStore } from '@/stores/userAuth'
import { errorMessage } from '@/utils/labels'
import AuthShell from '@/components/common/AuthShell.vue'

// /tg — opened by the bot's menu button inside Telegram. Telegram puts the
// signed launch data in the address (#tgWebAppData=…); the panel checks it
// and signs in the bound user, then the user center opens.
const { t } = useI18n()
const router = useRouter()
const ua = useUserAuthStore()

const busy = ref(true)
const message = ref('')
// Telegram Web shows Mini Apps in a frame, where the session cookie is not kept
const framed = window.top !== window.self

function launchData(): string {
  const hash = new URLSearchParams(window.location.hash.replace(/^#/, ''))
  return hash.get('tgWebAppData') ?? ''
}
// the launch data stays out of the address bar and history
const data = launchData()
if (data) history.replaceState(history.state, '', window.location.pathname)

async function signIn() {
  message.value = ''
  if (!data) {
    message.value = t('tg.notTelegram')
    busy.value = false
    return
  }
  busy.value = true
  try {
    const u = await ua.loginTelegram(data)
    if (u) {
      await router.replace({ name: 'user-home' })
      return
    }
    message.value = framed ? t('tg.inFrame') : t('tg.notTelegram')
  } catch (e) {
    if (isApiError(e) && e.code === 'telegram_not_bound') message.value = t('tg.notBound')
    else if (isApiError(e) && e.status === 404) message.value = t('tg.unavailable')
    else message.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
onMounted(signIn)
</script>

<template>
  <AuthShell :title="t('tg.title')">
    <div v-if="busy" class="flex items-center justify-center gap-2 py-6 text-[13.5px] text-ink-2">
      <NSpin size="small" />{{ t('tg.signingIn') }}
    </div>
    <div v-else class="flex flex-col gap-4 py-2">
      <p class="m-0 text-[13.5px] leading-relaxed text-ink-2">{{ message }}</p>
      <a v-if="framed" class="m-link text-[13.5px]" href="/user" target="_blank" rel="noopener">{{ t('tg.openBrowser') }}</a>
      <NButton v-else-if="data" block @click="signIn">{{ t('tg.retry') }}</NButton>
    </div>
  </AuthShell>
</template>
