<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import { ExternalLink, Send } from '@lucide/vue'
import type { TelegramBindCode } from '@/api/types'
import { usersApi } from '@/api/users'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import CopyText from '@/components/common/CopyText.vue'
import TimeText from '@/components/common/TimeText.vue'

// A user's Telegram in the user dialog: bound (with 解绑) or 绑定, which
// makes a one-time code. The user opens the t.me link (or sends the command
// to the bot); the bot only ever answers accounts bound this way.
const props = defineProps<{ userId: string; telegramId?: number | null; canWrite: boolean }>()
const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n()

const code = ref<TelegramBindCode | null>(null)
const busy = ref(false)

async function generate() {
  busy.value = true
  try {
    code.value = await usersApi.telegramBindCode(props.userId)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

async function unbind() {
  if (!(await confirmDialog({ content: t('usr.tg.unbindConfirm'), danger: true }))) return
  busy.value = true
  try {
    await usersApi.telegramUnbind(props.userId)
    feedback.success(t('usr.tg.unbound'))
    code.value = null
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <div class="flex flex-wrap items-center gap-2">
      <span v-if="telegramId" class="mono">{{ telegramId }}</span>
      <span v-else class="text-ink-3">{{ t('usr.telegramUnbound') }}</span>
      <template v-if="canWrite">
        <NButton v-if="telegramId" size="tiny" secondary type="error" :loading="busy" @click="unbind">{{ t('usr.tg.unbind') }}</NButton>
        <NButton v-else size="tiny" secondary :loading="busy" @click="generate">
          <template #icon><Send :size="12" /></template>
          {{ code ? t('usr.tg.regenerate') : t('usr.tg.bind') }}
        </NButton>
      </template>
    </div>
    <div v-if="code && !telegramId" class="flex flex-col gap-1.5 rounded-md border border-line bg-surface-2 px-3 py-2.5 text-[12.5px]">
      <div class="text-ink-2">{{ code.link ? t('usr.tg.howTo') : t('usr.tg.howToCommand') }}</div>
      <div v-if="code.link" class="flex min-w-0 items-center gap-2">
        <a :href="code.link" target="_blank" rel="noopener" class="m-link inline-flex min-w-0 items-center gap-1">
          <ExternalLink :size="12" class="flex-none" /><span class="truncate">{{ code.link }}</span>
        </a>
        <CopyText :text="code.link" icon-only />
      </div>
      <div class="flex items-center gap-2">
        <span v-if="code.link" class="text-ink-3">{{ t('usr.tg.orSend') }}</span>
        <CopyText :text="code.command" />
      </div>
      <div class="text-ink-3">
        <i18n-t keypath="usr.tg.expires" scope="global">
          <template #time><TimeText :value="code.expires_at" /></template>
        </i18n-t>
      </div>
    </div>
  </div>
</template>
