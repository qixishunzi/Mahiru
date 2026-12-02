<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatBytes } from '@/utils/format'
import { share } from './report'

// A ranking: name, a bar of its share, bytes and percentage.
const props = defineProps<{
  items: { id: string; name: string; value: number; sub?: string; tone?: 'ok' }[]
  /** what the shares are of (the largest item when absent) */
  total?: number
}>()
const emit = defineEmits<{ pick: [id: string] }>()
const { t } = useI18n()
const base = computed(() => props.total || Math.max(...props.items.map((i) => i.value), 0))
</script>

<template>
  <div v-if="!items.length" class="py-6 text-center text-[12.5px] text-ink-3">{{ t('rpt.noData') }}</div>
  <ul v-else class="flex flex-col gap-2.5">
    <li v-for="it in items" :key="it.id">
      <component :is="'button'" type="button" class="block w-full text-left" @click="emit('pick', it.id)">
        <div class="flex items-baseline gap-2 text-[12.5px]">
          <span class="min-w-0 flex-1 truncate text-ink">{{ it.name }}</span>
          <span class="num flex-none text-ink-2">{{ formatBytes(it.value, 1) }}</span>
          <span class="num w-10 flex-none text-right text-ink-3">{{ share(it.value, base) }}</span>
        </div>
        <div v-if="it.sub" class="truncate text-[11.5px] text-ink-3">{{ it.sub }}</div>
        <div class="mt-1 h-1.5 overflow-hidden rounded-full bg-surface-2">
          <div class="h-full rounded-full bg-brand" :style="{ width: base ? `${Math.max((it.value / base) * 100, 1)}%` : '0' }" />
        </div>
      </component>
    </li>
  </ul>
</template>
