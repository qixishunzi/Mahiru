import { defineAsyncComponent, defineComponent, h } from 'vue'
import { NSkeleton } from 'naive-ui'

const ChartSkeleton = defineComponent({
  props: { height: { type: String, default: '260px' } },
  setup(props) {
    return () => h(NSkeleton, { style: { height: props.height, width: '100%', borderRadius: '6px' } })
  },
})

/** Lazily loaded chart component (ECharts is split into its own chunk). */
export const LazyChart = defineAsyncComponent({
  loader: () => import('./EChart.vue'),
  loadingComponent: ChartSkeleton,
  delay: 0,
})
