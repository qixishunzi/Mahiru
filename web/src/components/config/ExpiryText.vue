<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDate, formatDateTime } from '@/utils/format'
import { toneColor } from '@/utils/status'
import { expiryOf } from './configHelpers'

// Expiry date with days left; amber inside `warnDays`, red once expired.
const props = withDefaults(defineProps<{ at: string | null | undefined; warnDays?: number }>(), { warnDays: 30 })
const { t } = useI18n()

const e = computed(() => expiryOf(props.at, props.warnDays))
const label = computed(() => {
  const d = e.value.days
  if (d === null) return ''
  return d < 0 ? t('common.expiredAgo', { n: -d }) : t('common.expiresIn', { n: d })
})
</script>

<template>
  <span v-if="e.days === null" class="text-ink-3">—</span>
  <span v-else class="inline-flex flex-col gap-0.5 leading-snug" :title="formatDateTime(at)">
    <span class="num whitespace-nowrap">{{ formatDate(at) }}</span>
    <span class="whitespace-nowrap text-[11.5px]" :style="{ color: e.tone === 'ok' ? 'var(--m-text-3)' : toneColor(e.tone) }">{{ label }}</span>
  </span>
</template>
