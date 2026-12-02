<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput } from 'naive-ui'

// JSON editing in a monospace textarea with live validation. The model is
// the parsed value; it is only emitted while the text is valid JSON.

const props = withDefaults(
  defineProps<{
    modelValue: unknown
    rows?: number
    readonly?: boolean
    placeholder?: string
    /** Accepted top-level shape. */
    expect?: 'any' | 'object' | 'array'
  }>(),
  { rows: 8, readonly: false, expect: 'any' },
)
const emit = defineEmits<{ 'update:modelValue': [unknown]; valid: [boolean] }>()
const { t } = useI18n()

function stringify(v: unknown): string {
  if (v === undefined || v === null || v === '') return ''
  if (typeof v === 'string') {
    // already JSON text?
    try {
      JSON.parse(v)
      return v
    } catch {
      return JSON.stringify(v, null, 2)
    }
  }
  return JSON.stringify(v, null, 2)
}

const text = ref(stringify(props.modelValue))
const error = ref('')
let lastEmitted: string | null = null

watch(
  () => props.modelValue,
  (v) => {
    const s = JSON.stringify(v ?? null)
    if (s !== lastEmitted) {
      text.value = stringify(v)
      error.value = ''
    }
  },
)

function onInput(v: string) {
  text.value = v
  if (!v.trim()) {
    error.value = ''
    lastEmitted = 'null'
    emit('update:modelValue', null)
    emit('valid', true)
    return
  }
  try {
    const parsed: unknown = JSON.parse(v)
    if (props.expect === 'object' && (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed))) {
      throw new Error('expected a JSON object')
    }
    if (props.expect === 'array' && !Array.isArray(parsed)) throw new Error('expected a JSON array')
    error.value = ''
    lastEmitted = JSON.stringify(parsed)
    emit('update:modelValue', parsed)
    emit('valid', true)
  } catch (e) {
    error.value = t('common.jsonInvalid', { msg: e instanceof Error ? e.message : String(e) })
    emit('valid', false)
  }
}

function format() {
  try {
    text.value = JSON.stringify(JSON.parse(text.value), null, 2)
    error.value = ''
  } catch {
    // keep the current error
  }
}

const status = computed(() => (error.value ? 'error' : undefined))
</script>

<template>
  <div class="flex w-full flex-col gap-1">
    <NInput
      :value="text"
      type="textarea"
      :rows="rows"
      :readonly="readonly"
      :placeholder="placeholder"
      :status="status"
      class="mono"
      :input-props="{ spellcheck: false, autocomplete: 'off' }"
      @update:value="onInput"
    />
    <div class="flex items-center justify-between gap-2">
      <span class="text-[12px] text-bad">{{ error }}</span>
      <NButton v-if="!readonly && text.trim()" text size="tiny" @click="format">{{ t('common.jsonFormat') }}</NButton>
    </div>
  </div>
</template>
