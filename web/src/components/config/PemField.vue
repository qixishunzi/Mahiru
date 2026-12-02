<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput } from 'naive-ui'
import { FileUp } from '@lucide/vue'
import { readFileText } from '@/utils/browser'
import { reportError } from '@/services/feedback'

// PEM textarea with "read from file" (the file never leaves the browser
// except as part of the submitted form).

withDefaults(
  defineProps<{ modelValue: string; placeholder?: string; status?: 'error'; rows?: number; secret?: boolean }>(),
  { rows: 6, secret: false },
)
const emit = defineEmits<{ 'update:modelValue': [string] }>()
const { t } = useI18n()
const input = ref<HTMLInputElement | null>(null)

async function onFile(e: Event) {
  const el = e.target as HTMLInputElement
  const file = el.files?.[0]
  el.value = ''
  if (!file) return
  if (file.size > 256 * 1024) {
    reportError(new Error(t('cert.fileTooLarge')))
    return
  }
  try {
    emit('update:modelValue', (await readFileText(file)).trim())
  } catch (err) {
    reportError(err)
  }
}
</script>

<template>
  <div class="flex w-full flex-col gap-1.5">
    <NInput
      type="textarea"
      class="mono"
      :rows="rows"
      :value="modelValue"
      :placeholder="placeholder"
      :status="status"
      :input-props="{ spellcheck: false, autocomplete: 'off' }"
      @update:value="(v: string) => emit('update:modelValue', v)"
    />
    <div class="flex items-center justify-between gap-2">
      <span v-if="secret" class="text-[11.5px] text-ink-3">{{ t('cert.keyLocalHint') }}</span>
      <span v-else />
      <NButton size="tiny" secondary @click="input?.click()">
        <template #icon><FileUp :size="13" /></template>
        {{ t('cert.pickFile') }}
      </NButton>
      <input ref="input" type="file" class="hidden" accept=".pem,.crt,.cer,.key,.txt,text/plain" @change="onFile" />
    </div>
  </div>
</template>
