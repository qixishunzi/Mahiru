<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput } from 'naive-ui'
import { Check, Link2, Upload } from '@lucide/vue'
import { feedback, reportError } from '@/services/feedback'
import AccountAvatar from './AccountAvatar.vue'

const props = defineProps<{
  username?: string | null
  src?: string | null
  hasCustom?: boolean
  disabled?: boolean
  uploadFn: (file: File) => Promise<unknown>
  urlFn: (url: string) => Promise<unknown>
  resetFn: () => Promise<unknown>
  reloadFn: () => Promise<unknown>
}>()

const { t } = useI18n()
const input = ref<HTMLInputElement | null>(null)
const busy = ref(false)
const linkOpen = ref(false)
const link = ref('')

async function run(fn: () => Promise<unknown>, done: string): Promise<boolean> {
  busy.value = true
  try {
    await fn()
    await props.reloadFn()
    feedback.success(done)
    return true
  } catch (e) {
    reportError(e)
    return false
  } finally {
    busy.value = false
  }
}

function picked(e: Event) {
  const el = e.target as HTMLInputElement
  const file = el.files?.[0]
  el.value = ''
  if (!file) return
  if (file.size > 1 << 20) {
    feedback.error(t('auth.avatarTooLarge'))
    return
  }
  void run(() => props.uploadFn(file), t('auth.avatarSaved'))
}

async function saveLink() {
  const u = link.value.trim()
  if (!u) return
  if (await run(() => props.urlFn(u), t('auth.avatarSaved'))) {
    link.value = ''
    linkOpen.value = false
  }
}
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div class="flex flex-wrap items-center gap-3.5">
      <AccountAvatar :username="username" :src="src" :size="48" />
      <div class="flex flex-col gap-1.5">
        <div class="flex flex-wrap items-center gap-2">
          <NButton size="small" :loading="busy && !linkOpen" :disabled="disabled" @click="input?.click()">
            <template #icon><Upload :size="14" /></template>
            {{ t('auth.avatarUpload') }}
          </NButton>
          <NButton
            size="small"
            secondary
            :type="linkOpen ? 'primary' : 'default'"
            :disabled="disabled || busy"
            @click="linkOpen = !linkOpen"
          >
            <template #icon><Link2 :size="14" /></template>
            {{ t('auth.avatarLink') }}
          </NButton>
          <NButton
            v-if="hasCustom"
            size="small"
            quaternary
            :disabled="disabled || busy"
            @click="run(() => props.resetFn(), t('auth.avatarReset'))"
          >
            {{ t('auth.avatarDefault') }}
          </NButton>
        </div>
        <div class="text-[12px] text-ink-3">{{ t('auth.avatarHint') }}</div>
      </div>
    </div>
    <div v-if="linkOpen" class="flex max-w-md gap-2">
      <NInput v-model:value="link" size="small" placeholder="https://" :disabled="disabled" @keyup.enter="saveLink" />
      <NButton size="small" type="primary" :loading="busy" :disabled="disabled || !link.trim()" @click="saveLink">
        <template #icon><Check :size="14" /></template>
      </NButton>
    </div>
    <input ref="input" type="file" accept="image/png,image/jpeg,image/gif,image/webp" class="hidden" @change="picked" />
  </div>
</template>
