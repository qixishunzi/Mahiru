<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDynamicTags } from 'naive-ui'
import { feedback } from '@/services/feedback'

const props = withDefaults(
  defineProps<{
    modelValue: string[] | null | undefined
    /** Validate entries as IP addresses / CIDR blocks. */
    cidr?: boolean
    disabled?: boolean
    max?: number
  }>(),
  { cidr: false, disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [string[]] }>()
const { t } = useI18n()

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}(\/(3[0-2]|[12]?\d))?$/
const IPV6 = /^[0-9a-fA-F:]+(%\w+)?(\/(12[0-8]|1[01]\d|[1-9]?\d))?$/

function isCidr(v: string): boolean {
  return IPV4.test(v) || (v.includes(':') && IPV6.test(v))
}

const value = computed(() => props.modelValue ?? [])

function onUpdate(list: string[]) {
  const cleaned: string[] = []
  for (const raw of list) {
    const v = raw.trim()
    if (!v || cleaned.includes(v)) continue
    if (props.cidr && !isCidr(v)) {
      feedback.warning(t('common.invalidCidr', { v }))
      continue
    }
    cleaned.push(v)
  }
  emit('update:modelValue', cleaned)
}
</script>

<template>
  <NDynamicTags
    :value="value"
    :disabled="disabled"
    :max="max"
    :input-props="{ placeholder: t('common.tagsPlaceholder') }"
    @update:value="onUpdate"
  />
</template>
