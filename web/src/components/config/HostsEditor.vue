<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput } from 'naive-ui'
import { hostsToText, textToHosts } from './configHelpers'

// Static hosts as text: "domain ip [ip…]" per line. The model only changes
// while every non-empty line is valid.

const props = withDefaults(defineProps<{ modelValue: Record<string, string[]> | null | undefined; disabled?: boolean }>(), {
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [Record<string, string[]>]; valid: [boolean] }>()
const { t } = useI18n()

const text = ref(hostsToText(props.modelValue))
const bad = ref<number[]>([])
let last = JSON.stringify(props.modelValue ?? {})

watch(
  () => props.modelValue,
  (v) => {
    const s = JSON.stringify(v ?? {})
    if (s !== last) {
      text.value = hostsToText(v)
      bad.value = []
      last = s
    }
  },
)

function onInput(v: string) {
  text.value = v
  const r = textToHosts(v)
  bad.value = r.badLines
  emit('valid', !r.badLines.length)
  if (!r.badLines.length) {
    last = JSON.stringify(r.hosts)
    emit('update:modelValue', r.hosts)
  }
}
</script>

<template>
  <div class="flex w-full flex-col gap-1">
    <NInput
      type="textarea"
      class="mono"
      :rows="4"
      :value="text"
      :disabled="disabled"
      :status="bad.length ? 'error' : undefined"
      :placeholder="'app.internal 10.0.0.2\nexample.org 192.0.2.10 2001:db8::10'"
      :input-props="{ spellcheck: false }"
      @update:value="onInput"
    />
    <span class="text-[12px]" :class="bad.length ? 'text-bad' : 'text-ink-3'">
      {{ bad.length ? t('dnsp.hostsBadLines', { lines: bad.join(', ') }) : t('dnsp.hostsHint') }}
    </span>
  </div>
</template>
