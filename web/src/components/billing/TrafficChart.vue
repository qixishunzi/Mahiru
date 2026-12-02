<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { TrafficPoint } from '@/api/types'
import { useUiStore } from '@/stores/ui'
import { LazyChart } from '@/components/charts/LazyChart'
import { timeSeriesOption, toPairs, type SeriesInput } from '@/components/charts/options'
import { formatBytes } from '@/utils/format'

// Upload / download (and billed, when present) per bucket on one bytes axis.
// Colours follow the entity: download = slot 1, upload = slot 2, billed = slot 3.
const props = withDefaults(defineProps<{ points: TrafficPoint[]; height?: string; zoom?: boolean }>(), { height: '260px', zoom: false })
const { t } = useI18n()
const ui = useUiStore()

const hasBilled = computed(() => props.points.some((p) => p.billed > 0))

const option = computed(() => {
  const series: SeriesInput[] = [
    { name: t('common.down'), data: toPairs(props.points, (p) => p.down), slot: 0, area: true },
    { name: t('common.up'), data: toPairs(props.points, (p) => p.up), slot: 1 },
  ]
  if (hasBilled.value) series.push({ name: t('common.billed'), data: toPairs(props.points, (p) => p.billed), slot: 2 })
  return timeSeriesOption(ui.themeMode, series, (v) => formatBytes(v, 1), { zoom: props.zoom })
})
</script>

<template>
  <LazyChart :option="option" :height="height" />
</template>
