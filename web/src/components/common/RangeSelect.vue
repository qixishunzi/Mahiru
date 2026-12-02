<script setup lang="ts">
import { useI18n } from 'vue-i18n'

withDefaults(
  defineProps<{
    modelValue: string
    options?: string[]
  }>(),
  { options: () => ['1h', '6h', '24h', '7d', '30d'] },
)
defineEmits<{ 'update:modelValue': [string] }>()
const { t } = useI18n()
</script>

<template>
  <div class="inline-flex rounded-md border border-line bg-surface p-0.5" role="radiogroup">
    <button
      v-for="o in options"
      :key="o"
      type="button"
      role="radio"
      :aria-checked="modelValue === o"
      class="h-7 rounded px-2.5 text-[12.5px] transition-colors"
      :class="modelValue === o ? 'bg-brand-soft font-medium text-ink' : 'text-ink-2 hover:text-ink'"
      @click="$emit('update:modelValue', o)"
    >
      {{ t(`time.${o}`) }}
    </button>
  </div>
</template>
