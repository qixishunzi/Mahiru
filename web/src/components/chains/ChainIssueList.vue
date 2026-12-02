<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { CircleAlert, TriangleAlert } from '@lucide/vue'
import type { ChainIssue } from '@/api/types'

withDefaults(defineProps<{ issues: ChainIssue[]; compact?: boolean; clickable?: boolean }>(), {
  compact: false,
  clickable: false,
})
const emit = defineEmits<{ select: [ChainIssue] }>()
const { t, te } = useI18n()

function title(i: ChainIssue): string {
  const k = `chain.issues.code.${i.code}`
  return te(k) ? t(k) : i.code
}
</script>

<template>
  <ul class="m-0 flex list-none flex-col gap-1 p-0">
    <li
      v-for="(i, idx) in issues"
      :key="idx"
      class="flex items-start gap-2 rounded-md px-2 py-1.5 text-[12px]"
      :class="[
        i.level === 'error' ? 'bg-bad-soft' : 'bg-warn-soft',
        clickable && (i.node_id || i.edge_id) ? 'cursor-pointer hover:opacity-90' : '',
      ]"
      @click="clickable && (i.node_id || i.edge_id) && emit('select', i)"
    >
      <CircleAlert v-if="i.level === 'error'" :size="14" class="mt-px flex-none text-bad" />
      <TriangleAlert v-else :size="14" class="mt-px flex-none text-warn" />
      <div class="min-w-0">
        <div class="font-medium text-ink">
          {{ title(i) }}
          <span v-if="!compact && (i.node_id || i.edge_id)" class="mono ml-1 font-normal text-ink-3">{{ i.node_id || i.edge_id }}</span>
        </div>
        <div v-if="i.message && i.message !== i.code" class="m-prewrap text-ink-2">{{ i.message }}</div>
      </div>
    </li>
  </ul>
</template>
