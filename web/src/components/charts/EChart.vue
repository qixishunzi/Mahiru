<script setup lang="ts">
// Thin vue-echarts wrapper. Import it through `LazyChart` so ECharts is only
// downloaded by pages that actually draw charts.
import { computed } from 'vue'
import { use } from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { BarChart, LineChart, PieChart } from 'echarts/charts'
import {
  DataZoomComponent,
  GridComponent,
  LegendComponent,
  MarkLineComponent,
  TooltipComponent,
} from 'echarts/components'
import VChart from 'vue-echarts'
import type { EChartsCoreOption } from 'echarts/core'
import { useUiStore } from '@/stores/ui'
import { palettes } from '@/theme/palette'

use([CanvasRenderer, LineChart, BarChart, PieChart, GridComponent, TooltipComponent, LegendComponent, DataZoomComponent, MarkLineComponent])

const props = withDefaults(
  defineProps<{
    option: EChartsCoreOption
    height?: string
    loading?: boolean
  }>(),
  { height: '260px', loading: false },
)

const ui = useUiStore()

const themed = computed<EChartsCoreOption>(() => {
  const p = palettes[ui.themeMode]
  return {
    color: [...p.series],
    backgroundColor: 'transparent',
    textStyle: { color: p.text2, fontFamily: 'inherit' },
    animationDuration: 300,
    ...props.option,
  }
})
</script>

<template>
  <VChart
    :option="themed"
    :loading="loading"
    :loading-options="{ text: '', color: 'var(--m-brand)', maskColor: 'transparent' }"
    autoresize
    :style="{ height, width: '100%' }"
  />
</template>
