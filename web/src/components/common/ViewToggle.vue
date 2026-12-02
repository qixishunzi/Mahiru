<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { LayoutGrid, List } from '@lucide/vue'
import type { ViewMode } from '@/composables/useViewMode'

// Card / list switch shown next to a page's search box.
defineProps<{ modelValue: ViewMode }>()
const emit = defineEmits<{ 'update:modelValue': [ViewMode] }>()
const { t } = useI18n()
const options = [
  { value: 'card' as const, icon: LayoutGrid, label: 'common.viewCards' },
  { value: 'list' as const, icon: List, label: 'common.viewList' },
]
</script>

<template>
  <div class="inline-flex rounded-md border border-line p-0.5" role="group" :aria-label="t('common.viewMode')">
    <button
      v-for="o in options"
      :key="o.value"
      type="button"
      class="grid h-6 w-7 place-items-center rounded"
      :class="modelValue === o.value ? 'bg-brand-soft text-ink' : 'text-ink-3 hover:text-ink'"
      :aria-pressed="modelValue === o.value"
      :aria-label="t(o.label)"
      :title="t(o.label)"
      @click="emit('update:modelValue', o.value)"
    >
      <component :is="o.icon" :size="14" />
    </button>
  </div>
</template>
