<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NRadioButton, NRadioGroup } from 'naive-ui'
import { Download, Upload } from '@lucide/vue'
import { BLANK_TEMPLATES, MAX_TEMPLATE_BYTES, detectFormat, type FileFormat } from '@/api/templates'
import { feedback, reportError } from '@/services/feedback'

// Where a new config file template comes from: a file, pasted text, a link
// (administrators) or a blank starting point. Fills content (and, when it can
// tell, the name and format).
const props = withDefaults(defineProps<{ format: FileFormat; allowLink?: boolean; fetcher?: (url: string) => Promise<{ content: string; format: string; url: string; name: string }> }>(), {
  allowLink: false,
  fetcher: undefined,
})
const content = defineModel<string>('content', { required: true })
const emit = defineEmits<{ detected: [{ format?: FileFormat; name?: string; url?: string }]; ready: [] }>()
const { t } = useI18n()

type Source = 'upload' | 'paste' | 'link' | 'blank'
const source = ref<Source>('upload')
const fileName = ref('')
const url = ref('')
const fetching = ref(false)
const input = ref<HTMLInputElement | null>(null)

function pick(s: Source) {
  source.value = s
  if (s === 'blank') {
    content.value = BLANK_TEMPLATES[props.format]
    emit('ready')
  }
}

async function onFile(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  if (f.size > MAX_TEMPLATE_BYTES) {
    feedback.error(t('ftpl.tooLarge'))
    return
  }
  const text = await f.text()
  content.value = text
  fileName.value = f.name
  const fmt = detectFormat(text)
  emit('detected', { format: fmt || undefined, name: f.name.replace(/\.[^.]+$/, '') })
  emit('ready')
}

function onPaste(v: string) {
  content.value = v
  const fmt = detectFormat(v)
  if (fmt) emit('detected', { format: fmt })
}

async function fetchUrl() {
  if (!props.fetcher || !url.value.trim()) return
  fetching.value = true
  try {
    const r = await props.fetcher(url.value.trim())
    content.value = r.content
    emit('detected', { format: (r.format || undefined) as FileFormat | undefined, name: r.name, url: r.url })
    emit('ready')
    feedback.success(t('ftpl.fetched'))
  } catch (e) {
    reportError(e)
  } finally {
    fetching.value = false
  }
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <NRadioGroup :value="source" size="small" @update:value="pick">
      <NRadioButton value="upload">{{ t('ftpl.sources.upload') }}</NRadioButton>
      <NRadioButton value="paste">{{ t('ftpl.sources.paste') }}</NRadioButton>
      <NRadioButton v-if="allowLink" value="link">{{ t('ftpl.sources.link') }}</NRadioButton>
      <NRadioButton value="blank">{{ t('ftpl.sources.blank') }}</NRadioButton>
    </NRadioGroup>
    <div v-if="source === 'upload'" class="flex items-center gap-2">
      <input ref="input" type="file" class="hidden" accept=".yaml,.yml,.json,.conf,.lcf,.qx,.txt" @change="onFile" />
      <NButton size="small" @click="input?.click()">
        <template #icon><Upload :size="14" /></template>
        {{ t('ftpl.pickFile') }}
      </NButton>
      <span class="truncate text-[12.5px] text-ink-3">{{ fileName }}</span>
    </div>
    <div v-else-if="source === 'link'" class="flex gap-2">
      <NInput v-model:value="url" size="small" :placeholder="t('ftpl.url')" @keyup.enter="fetchUrl" />
      <NButton size="small" :loading="fetching" :disabled="!url.trim()" @click="fetchUrl">
        <template #icon><Download :size="14" /></template>
        {{ t('ftpl.fetch') }}
      </NButton>
    </div>
    <NInput
      v-if="source === 'paste' || content"
      type="textarea"
      class="mono text-[12px]"
      :value="content"
      :rows="8"
      :readonly="source !== 'paste'"
      :input-props="{ spellcheck: false }"
      @update:value="onPaste"
    />
  </div>
</template>
