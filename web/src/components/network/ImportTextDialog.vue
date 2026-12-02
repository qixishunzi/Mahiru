<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NInput, NModal, NUpload, type UploadFileInfo } from 'naive-ui'
import { FileUp } from '@lucide/vue'
import { errorMessage } from '@/utils/labels'
import { readFileText } from '@/utils/browser'

// Paste (or load from a local file) share links / subscription content and
// submit it to an import endpoint. The page renders the result summary.

const props = withDefaults(
  defineProps<{
    show: boolean
    title: string
    hint?: string
    placeholder?: string
    submitText?: string
    submit: (text: string) => Promise<unknown>
  }>(),
  {},
)
const emit = defineEmits<{ 'update:show': [boolean]; done: [unknown] }>()
const { t } = useI18n()

const text = ref('')
const busy = ref(false)
const error = ref('')

watch(
  () => props.show,
  (s) => {
    if (s) {
      text.value = ''
      error.value = ''
    }
  },
)

async function onFile(opts: { file: UploadFileInfo }) {
  const f = opts.file.file
  if (!f) return
  if (f.size > 4 * 1024 * 1024) {
    error.value = t('netc.import.tooLarge')
    return
  }
  try {
    text.value = await readFileText(f)
  } catch (e) {
    error.value = errorMessage(e)
  }
}

async function run() {
  if (!text.value.trim()) return
  busy.value = true
  error.value = ''
  try {
    const r = await props.submit(text.value)
    emit('done', r)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <NModal :show="show" preset="card" :title="title" style="width: min(640px, calc(100vw - 32px))" @update:show="emit('update:show', $event)">
    <div class="flex flex-col gap-3">
      <p v-if="hint" class="m-0 text-[13px] text-ink-3">{{ hint }}</p>
      <slot name="before" />
      <NInput
        v-model:value="text"
        type="textarea"
        class="mono"
        :rows="10"
        :placeholder="placeholder"
        :input-props="{ spellcheck: false, autocomplete: 'off' }"
      />
      <div class="flex flex-wrap items-center justify-between gap-2">
        <NUpload :show-file-list="false" :default-upload="false" accept=".txt,.yaml,.yml,.json,.conf" @change="onFile">
          <NButton size="small" quaternary>
            <template #icon><FileUp :size="14" /></template>
            {{ t('netc.import.fromFile') }}
          </NButton>
        </NUpload>
        <span class="num text-[12px] text-ink-3">{{ t('netc.import.lines', { n: text.split('\n').filter((l) => l.trim()).length }) }}</span>
      </div>
      <NAlert v-if="error" type="error" :show-icon="false">{{ error }}</NAlert>
      <slot name="result" />
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.close') }}</NButton>
        <NButton type="primary" :loading="busy" :disabled="!text.trim()" @click="run">{{ submitText ?? t('common.import') }}</NButton>
      </div>
    </div>
  </NModal>
</template>
