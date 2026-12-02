<script setup lang="ts">
import { computed } from 'vue'
import StatusTag from '@/components/common/StatusTag.vue'
import { isTaskTerminal } from './metrics'

const props = defineProps<{ status: string; progress?: number | null; compact?: boolean }>()
const running = computed(() => !isTaskTerminal(props.status) && props.status !== 'queued')
const pct = computed(() => Math.max(0, Math.min(100, props.progress ?? 0)))
</script>

<template>
  <div class="flex min-w-0 items-center gap-2">
    <StatusTag :value="status" field="task_status" />
    <div v-if="running && !compact" class="flex min-w-[72px] flex-1 items-center gap-1.5">
      <div class="h-1 flex-1 overflow-hidden rounded-full bg-surface-3">
        <div class="h-full rounded-full bg-brand transition-[width] duration-300" :style="{ width: `${pct}%` }" />
      </div>
      <span class="num w-8 text-right text-[11.5px] text-ink-3">{{ pct }}%</span>
    </div>
  </div>
</template>
