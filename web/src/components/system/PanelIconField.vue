<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput } from 'naive-ui'
import { Check, Link2, Upload } from '@lucide/vue'
import { systemApi } from '@/api/system'
import { useSystemStore } from '@/stores/system'
import { feedback, reportError } from '@/services/feedback'
import { iconUrl } from '@/components/common/BrandMark.vue'

// 面板图标: shown in the sidebar, on the login page and as the browser tab
// icon. Saved at once (not with the settings form). From a file or from an
// image link (the panel downloads it and serves its own copy).
defineProps<{ disabled?: boolean }>()
const { t } = useI18n()
const system = useSystemStore()
const input = ref<HTMLInputElement | null>(null)
const busy = ref(false)
const version = computed(() => system.info?.icon_version ?? 0)
const linkOpen = ref(false)
const link = ref('')

async function run(fn: () => Promise<unknown>, done: string): Promise<boolean> {
  busy.value = true
  try {
    await fn()
    await system.load(true)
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
    feedback.error(t('sett.iconTooLarge'))
    return
  }
  void run(() => systemApi.uploadIcon(file), t('sett.iconSaved'))
}

async function saveLink() {
  const u = link.value.trim()
  if (!u) return
  if (await run(() => systemApi.iconFromUrl(u), t('sett.iconSaved'))) {
    link.value = ''
    linkOpen.value = false
  }
}
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div class="flex items-center gap-3">
      <img :src="iconUrl(version)" alt="" class="h-12 w-12 flex-none rounded-lg bg-white object-cover ring-1 ring-black/5" />
      <div class="flex flex-wrap gap-2">
        <NButton size="small" :loading="busy && !linkOpen" :disabled="disabled" @click="input?.click()">
          <template #icon><Upload :size="14" /></template>
          {{ t('sett.iconUpload') }}
        </NButton>
        <NButton size="small" secondary :type="linkOpen ? 'primary' : 'default'" :disabled="disabled || busy" @click="linkOpen = !linkOpen">
          <template #icon><Link2 :size="14" /></template>
          {{ t('sett.iconLink') }}
        </NButton>
        <NButton
          v-if="version"
          size="small"
          quaternary
          :disabled="disabled || busy"
          @click="run(() => systemApi.resetIcon(), t('sett.iconReset'))"
        >
          {{ t('sett.iconDefault') }}
        </NButton>
      </div>
    </div>
    <div v-if="linkOpen" class="flex gap-2">
      <NInput v-model:value="link" size="small" placeholder="https://" :disabled="disabled" @keyup.enter="saveLink" />
      <NButton size="small" type="primary" :loading="busy" :disabled="disabled || !link.trim()" @click="saveLink">
        <template #icon><Check :size="14" /></template>
      </NButton>
    </div>
    <input ref="input" type="file" accept="image/png,image/jpeg,image/gif,image/webp" class="hidden" @change="picked" />
  </div>
</template>
