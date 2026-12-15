<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSwitch } from 'naive-ui'
import { reportApi, type DayRange } from '@/api/report'
import { useAsync } from '@/composables/useAsync'
import { useUiStore } from '@/stores/ui'
import { palettes } from '@/theme/palette'
import { formatBytes } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import { LazyChart } from '@/components/charts/LazyChart'
import { stackedBarsOption } from '@/components/charts/options'
import ReportRange from './ReportRange.vue'
import RankList from './RankList.vue'
import { presetRange } from './report'

// 按节点: one node's traffic per day and its users.
const props = defineProps<{ nodeId: string }>()
const emit = defineEmits<{ 'update:nodeId': [string] }>()
const { t } = useI18n()
const ui = useUiStore()
const range = ref<DayRange>(presetRange('30d'))
const billed = ref(true)
const rep = useAsync((signal) => (props.nodeId ? reportApi.node(props.nodeId, range.value, signal) : Promise.resolve(null)), { keepData: true })
watch(
  () => [props.nodeId, range.value],
  () => void rep.run(),
)
const d = computed(() => (props.nodeId ? rep.data.value : null))
const fmt = (v: number) => formatBytes(v, 1)
const amount = (x: { up: number; down: number; billed: number }) => (billed.value ? x.billed : x.up + x.down)
const dailyOption = computed(() => {
  const days = d.value?.days
  if (!days) return null
  const p = palettes[ui.themeMode]
  return stackedBarsOption(
    ui.themeMode,
    days.map((x) => x.day),
    [
      { name: t('rpt.down'), data: days.map((x) => x.down), color: p.series[0] },
      { name: t('rpt.up'), data: days.map((x) => x.up), color: p.series[1] },
    ],
    fmt,
  )
})
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="flex flex-wrap items-center gap-2">
      <div class="w-full sm:w-[240px]">
        <RefSelect
          resource="nodes"
          size="small"
          :model-value="nodeId || null"
          :placeholder="t('rpt.pickNode')"
          @update:model-value="(v) => emit('update:nodeId', typeof v === 'string' ? v : '')"
        />
      </div>
      <ReportRange v-model="range" />
      <label class="flex items-center gap-1.5 text-[12.5px] text-ink-2"> <NSwitch v-model:value="billed" size="small" />{{ t('rpt.billed') }} </label>
    </div>
    <div v-if="!nodeId" class="m-panel px-4 py-12 text-center text-[13px] text-ink-3">{{ t('rpt.pickNodeFirst') }}</div>
    <AsyncState v-else :loading="rep.loading.value && !d" :error="rep.error.value" @retry="rep.run">
      <div v-if="d" class="flex flex-col gap-3">
        <div class="grid grid-cols-3 gap-2.5">
          <div v-for="k in ['up', 'down', 'total'] as const" :key="k" class="m-panel flex min-w-0 flex-col gap-1 px-3.5 py-3">
            <span class="text-[12.5px] text-ink-3">{{ t(`rpt.${k}`) }}</span>
            <span class="num truncate text-[18px] font-semibold leading-tight text-ink sm:text-[20px]">{{
              fmt(k === 'up' ? d.up : k === 'down' ? d.down : amount(d))
            }}</span>
          </div>
        </div>
        <div class="text-[12px] text-ink-3">{{ d.node.server }} · {{ t('rpt.rangeLine', { from: d.from, to: d.to }) }}</div>
        <section class="m-panel p-4">
          <div class="mb-2 text-[14px] font-semibold text-ink">{{ t('rpt.dailyUpDown') }}</div>
          <LazyChart v-if="dailyOption" :option="dailyOption" height="220px" />
        </section>
        <section class="m-panel p-4">
          <div class="mb-3 text-[14px] font-semibold text-ink">{{ t('rpt.nodeUsers') }}</div>
          <RankList :items="d.users.map((u) => ({ id: u.id, name: u.name || u.id, value: amount(u) }))" :total="amount(d)" />
        </section>
      </div>
    </AsyncState>
  </div>
</template>
