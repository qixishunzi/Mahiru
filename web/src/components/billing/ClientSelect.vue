<script setup lang="ts">
import { computed, onMounted, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect } from 'naive-ui'
import { useCapabilityStore } from '@/stores/capabilities'
import { DOCUMENTED_FORMATS } from './subscriptionUrl'

// Subscription client / format picker fed by GET /capabilities/clients, with
// the formats documented in docs/API.md as a fallback.
const props = withDefaults(
  defineProps<{
    modelValue: string | null | undefined
    /** Offer "any" (templates applying to every client). */
    allowAny?: boolean
    size?: 'small' | 'medium'
    disabled?: boolean
    placeholder?: string
  }>(),
  { allowAny: false, size: 'medium', disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [string] }>()
const { t } = useI18n()
const caps = useCapabilityStore()

const clients = shallowRef<{ id: string; name: string }[]>([])
onMounted(async () => {
  try {
    clients.value = (await caps.loadClients()).map((c) => ({ id: c.id, name: c.name || c.id }))
  } catch {
    clients.value = DOCUMENTED_FORMATS.map((f) => ({ id: f, name: f }))
  }
})

const options = computed(() => {
  const out = clients.value.map((c) => ({ label: c.name === c.id ? c.id : `${c.name} · ${c.id}`, value: c.id }))
  if (props.allowAny) out.unshift({ label: t('enum.all'), value: 'any' })
  const v = props.modelValue
  if (v && !out.some((o) => o.value === v)) out.push({ label: v, value: v })
  return out
})
</script>

<template>
  <NSelect
    :value="modelValue || null"
    :options="options"
    :size="size"
    :disabled="disabled"
    :placeholder="placeholder"
    filterable
    tag
    :consistent-menu-width="false"
    @update:value="(v: string) => emit('update:modelValue', v)"
  />
</template>
