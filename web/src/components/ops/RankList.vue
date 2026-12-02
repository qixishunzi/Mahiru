<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTooltip } from 'naive-ui'
import type { TopRow } from '@/api/types'
import { formatBytes } from '@/utils/format'
import { resourceLink } from '@/router/links'

// Compact ranking: name, proportional bar, total. Bars share one scale (the
// maximum in the list) so lengths compare directly.
const props = defineProps<{ items: TopRow[]; resource?: string }>()
const { t } = useI18n()

const rows = computed(() => {
  const list = props.items.map((r) => ({ ...r, total: (r.up ?? 0) + (r.down ?? 0) }))
  list.sort((a, b) => b.total - a.total)
  const max = Math.max(1, ...list.map((r) => r.total))
  return list.map((r) => ({ ...r, pct: (r.total / max) * 100 }))
})
</script>

<template>
  <ol class="m-0 flex list-none flex-col gap-2.5 p-0">
    <li v-for="(r, i) in rows" :key="r.id" class="grid grid-cols-[20px_minmax(0,1fr)_auto] items-center gap-x-2 gap-y-1">
      <span class="num text-[12px] text-ink-3">{{ i + 1 }}</span>
      <div class="min-w-0">
        <RouterLink v-if="resource" :to="resourceLink(resource, r.id)" class="m-link block truncate text-[13px]" :title="r.name || r.id">
          {{ r.name || r.id }}
        </RouterLink>
        <span v-else class="block truncate text-[13px]" :title="r.name || r.id">{{ r.name || r.id }}</span>
      </div>
      <NTooltip>
        <template #trigger>
          <span class="num cursor-default text-right text-[12.5px] text-ink">{{ formatBytes(r.total) }}</span>
        </template>
        <div class="num text-[12px]">
          <div>{{ t('common.up') }} {{ formatBytes(r.up) }}</div>
          <div>{{ t('common.down') }} {{ formatBytes(r.down) }}</div>
          <div>{{ t('common.billed') }} {{ formatBytes(r.billed) }}</div>
        </div>
      </NTooltip>
      <div class="col-span-2 col-start-2 h-1 overflow-hidden rounded-full bg-surface-3">
        <div class="h-full rounded-full" :style="{ width: `${r.pct}%`, background: 'var(--m-series-1)' }" />
      </div>
    </li>
  </ol>
</template>
