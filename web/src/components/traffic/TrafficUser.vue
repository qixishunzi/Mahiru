<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCollapse, NCollapseItem, NSwitch } from 'naive-ui'
import { Download } from '@lucide/vue'
import { reportApi, type DayRange, type ReportDay, type UserPeriod } from '@/api/report'
import { useAsync } from '@/composables/useAsync'
import { useUiStore } from '@/stores/ui'
import { palettes } from '@/theme/palette'
import { formatBytes, formatDate } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import MeterBar from '@/components/common/MeterBar.vue'
import { LazyChart } from '@/components/charts/LazyChart'
import { donutOption, stackedBarsOption } from '@/components/charts/options'
import LedgerTable from '@/components/billing/LedgerTable.vue'
import UserPeriodBar from './UserPeriodBar.vue'
import RankList from './RankList.vue'
import { downloadCsv, share } from './report'

// 按用户: one user's traffic over their plan period, like miaomiaowux's
// 流量明细 · 按用户 (the ledger rows are in 明细表 at the bottom).
const props = defineProps<{ userId: string; period: UserPeriod; range: DayRange }>()
const emit = defineEmits<{ 'update:userId': [string]; 'update:period': [UserPeriod]; 'update:range': [DayRange] }>()
const { t } = useI18n()
const ui = useUiStore()
const billed = ref(true)

const rep = useAsync((signal) => (props.userId ? reportApi.user(props.userId, props.period, props.range, signal) : Promise.resolve(null)), {
  keepData: true,
})
watch(
  () => [props.userId, props.period, props.range.from, props.range.to],
  () => void rep.run(),
)
const d = computed(() => (props.userId ? rep.data.value : null))
const fmt = (v: number) => formatBytes(v, 1)
const amount = (x: { up: number; down: number; billed: number }) => (billed.value ? x.billed : x.up + x.down)
const total = computed(() => (d.value ? amount(d.value) : 0))

const plan = computed(() => {
  const p = d.value?.plan
  if (!p) return null
  const end = p.end ? new Date(p.end) : null
  const daysLeft = end ? Math.max(Math.ceil((end.getTime() - Date.now()) / 86_400_000), 0) : null
  const pct = !p.unlimited && p.limit > 0 ? (p.used / p.limit) * 100 : null
  const forecast = !p.unlimited && p.limit > 0 && daysLeft !== null ? ((p.used + (d.value?.avg7 ?? 0) * daysLeft) / p.limit) * 100 : null
  return { ...p, daysLeft, pct, forecast }
})
const activeDays = computed(() => (d.value?.days ?? []).filter((x) => x.up + x.down > 0).length)
const peak = computed<ReportDay | null>(() => {
  let best: ReportDay | null = null
  for (const x of d.value?.days ?? []) if (amount(x) > 0 && (!best || amount(x) > amount(best))) best = x
  return best
})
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
const donut = computed(() => {
  const s = d.value?.servers
  if (!s) return null
  const p = palettes[ui.themeMode]
  return donutOption(
    ui.themeMode,
    s.map((x, i) => ({ name: x.name || x.id, value: amount(x), color: i < 4 ? p.series[i]! : p.borderStrong })),
    fmt,
  )
})
const serverColor = (i: number) => (i < 4 ? palettes[ui.themeMode].series[i]! : palettes[ui.themeMode].borderStrong)
const nodeServer = computed(() => {
  const m: Record<string, string> = {}
  for (const s of d.value?.servers ?? []) for (const n of s.nodes) m[n.id] = s.name || s.id
  return m
})

function exportCsv() {
  if (!d.value) return
  downloadCsv(
    `mahiru-${d.value.user.username}-${d.value.from}-${d.value.to}.csv`,
    ['date', 'up_bytes', 'down_bytes', 'billed_bytes'],
    d.value.days.map((x) => [x.day, x.up, x.down, x.billed]),
  )
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <UserPeriodBar
      :user-id="userId"
      :period="period"
      :range="range"
      @update:user-id="(v) => emit('update:userId', v)"
      @update:period="(v) => emit('update:period', v)"
      @update:range="(v) => emit('update:range', v)"
    >
      <label class="flex items-center gap-1.5 text-[12.5px] text-ink-2">
        <NSwitch v-model:value="billed" size="small" />{{ t('rpt.billed') }}
      </label>
      <NButton size="small" :disabled="!d" @click="exportCsv">
        <template #icon><Download :size="14" /></template>
        {{ t('rpt.export') }}
      </NButton>
    </UserPeriodBar>

    <div v-if="!userId" class="m-panel px-4 py-12 text-center text-[13px] text-ink-3">{{ t('rpt.pickUserFirst') }}</div>
    <AsyncState v-else :loading="rep.loading.value && !d" :error="rep.error.value" @retry="rep.run">
      <div v-if="d" class="flex flex-col gap-4">
        <div class="grid grid-cols-3 gap-3.5">
          <div v-for="k in ['up', 'down', 'total'] as const" :key="k" class="m-panel flex min-w-0 flex-col gap-1.5 px-4 py-3.5">
            <span class="text-[12.5px] text-ink-3">{{ t(`rpt.${k}`) }}</span>
            <span class="num truncate text-[18px] font-semibold leading-tight text-ink sm:text-[20px]">{{
              fmt(k === 'up' ? d.up : k === 'down' ? d.down : total)
            }}</span>
          </div>
        </div>
        <div class="text-[12px] text-ink-3">{{ t('rpt.rangeLine', { from: d.from, to: d.to }) }}</div>

        <section v-if="plan" class="m-panel flex flex-col gap-3.5 p-5">
          <div class="flex flex-wrap items-baseline gap-x-2">
            <span class="text-[14px] font-semibold text-ink">{{ plan.name }}</span>
            <span class="text-[12px] text-ink-3"
              >{{ formatDate(plan.start) }} — {{ plan.end ? formatDate(plan.end) : t('rpt.noEnd') }} · {{ t('rpt.billedShort') }}</span
            >
          </div>
          <div class="num">
            <span class="text-[24px] font-semibold text-ink">{{ fmt(plan.used) }}</span>
            <span class="text-[13px] text-ink-3"> / {{ plan.unlimited ? t('rpt.unlimitedTraffic') : fmt(plan.limit) }}</span>
          </div>
          <MeterBar :value="plan.pct" :show-label="false" />
          <div v-if="plan.pct !== null" class="text-[12px] text-ink-3">
            {{ t('rpt.remain', { v: fmt(Math.max(plan.limit - plan.used, 0)) }) }}
            <template v-if="plan.daysLeft !== null"> · {{ t('rpt.daysLeft', { n: plan.daysLeft }) }}</template>
            <template v-if="plan.forecast !== null"> · {{ t('rpt.forecast', { avg: fmt(d.avg7), pct: `${Math.round(plan.forecast)}%` }) }}</template>
          </div>
          <div class="grid grid-cols-2 gap-3.5">
            <div class="rounded-md border border-line px-4 py-3">
              <div class="text-[12px] text-ink-3">{{ t('rpt.serversUsed') }}</div>
              <div class="num text-[18px] font-semibold text-ink">{{ d.servers.length }}</div>
              <div class="text-[11.5px] text-ink-3">{{ t('rpt.nodesN', { n: d.nodes.length }) }}</div>
            </div>
            <div class="rounded-md border border-line px-4 py-3">
              <div class="text-[12px] text-ink-3">{{ t('rpt.avg7') }}</div>
              <div class="num text-[18px] font-semibold text-ink">{{ fmt(d.avg7) }}</div>
            </div>
          </div>
        </section>

        <div v-if="!total" class="m-panel px-4 py-12 text-center text-[13px] text-ink-3">{{ t('rpt.noData') }}</div>
        <template v-else>
          <section class="m-panel p-5">
            <div class="mb-3 flex items-baseline gap-2">
              <span class="text-[14px] font-semibold text-ink">{{ t('rpt.serverShare') }}</span>
              <span class="text-[12px] text-ink-3">{{ t('rpt.rangeTotal') }}</span>
            </div>
            <div class="flex flex-col items-center gap-4 sm:flex-row">
              <div class="relative w-[160px] flex-none">
                <LazyChart v-if="donut" :option="donut" height="160px" />
                <div class="pointer-events-none absolute inset-0 grid place-items-center text-center">
                  <div>
                    <div class="num text-[14px] font-semibold text-ink">{{ fmt(total) }}</div>
                    <div class="text-[11px] text-ink-3">{{ t('rpt.serversN', { n: d.servers.length }) }}</div>
                  </div>
                </div>
              </div>
              <ul class="flex w-full min-w-0 flex-1 flex-col gap-1.5 text-[12.5px]">
                <li v-for="(s, i) in d.servers" :key="s.id" class="flex items-center gap-2">
                  <span class="h-2.5 w-2.5 flex-none rounded-sm" :style="{ background: serverColor(i) }" />
                  <span class="min-w-0 flex-1 truncate text-ink-2">{{ s.name || s.id }}</span>
                  <span class="num text-ink-2">{{ fmt(amount(s)) }}</span>
                  <span class="num w-10 text-right text-ink-3">{{ share(amount(s), total) }}</span>
                </li>
              </ul>
            </div>
          </section>

          <div class="grid grid-cols-3 gap-3.5">
            <div class="m-panel px-4 py-3.5">
              <div class="text-[12px] text-ink-3">{{ t('rpt.activeDays') }}</div>
              <div class="num text-[16px] font-semibold text-ink">{{ activeDays }} / {{ d.days.length }}</div>
            </div>
            <div class="m-panel min-w-0 px-4 py-3.5">
              <div class="text-[12px] text-ink-3">{{ t('rpt.peakDay') }}</div>
              <div class="num truncate text-[16px] font-semibold text-ink">{{ peak ? fmt(amount(peak)) : '—' }}</div>
              <div v-if="peak" class="num text-[11.5px] text-ink-3">{{ peak.day.slice(5) }}</div>
            </div>
            <div class="m-panel px-4 py-3.5">
              <div class="text-[12px] text-ink-3">{{ t('rpt.rangeAvg') }}</div>
              <div class="num text-[16px] font-semibold text-ink">{{ fmt(total / Math.max(d.days.length, 1)) }}</div>
            </div>
          </div>

          <section class="m-panel p-5">
            <div class="mb-3 text-[14px] font-semibold text-ink">{{ t('rpt.dailyUpDown') }}</div>
            <LazyChart v-if="dailyOption" :option="dailyOption" height="220px" />
          </section>

          <section class="m-panel p-5">
            <div class="mb-0.5 text-[14px] font-semibold text-ink">{{ t('rpt.nodeRank') }}</div>
            <div class="mb-3 text-[12px] text-ink-3">{{ t('rpt.nodeRankHint') }}</div>
            <RankList :items="d.nodes.map((n) => ({ id: n.id, name: n.name || n.id, value: amount(n), sub: nodeServer[n.id] }))" :total="total" />
          </section>

          <section class="m-panel p-5">
            <div class="mb-0.5 text-[14px] font-semibold text-ink">{{ t('rpt.serverSummary') }}</div>
            <div class="mb-3 text-[12px] text-ink-3">{{ t('rpt.serverSummaryHint') }}</div>
            <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
              <div v-for="s in d.servers" :key="s.id" class="rounded-md border border-line p-3.5">
                <div class="flex items-baseline gap-2">
                  <span class="min-w-0 flex-1 truncate text-[13px] font-medium text-ink">{{ s.name || s.id }}</span>
                  <span class="num text-[13px] font-semibold text-ink">{{ fmt(amount(s)) }}</span>
                  <span class="num text-[12px] text-ink-3">{{ share(amount(s), total) }}</span>
                </div>
                <ul class="mt-1.5 flex flex-col gap-1 text-[12px]">
                  <li v-for="n in s.nodes" :key="n.id" class="flex gap-2">
                    <span class="min-w-0 flex-1 truncate text-ink-2">{{ n.name || n.id }}</span>
                    <span class="num text-ink-3">{{ fmt(amount(n)) }}</span>
                  </li>
                </ul>
              </div>
            </div>
          </section>
        </template>

        <NCollapse>
          <NCollapseItem :title="t('rpt.detail')" name="ledger">
            <LedgerTable :user-id="userId" />
          </NCollapseItem>
        </NCollapse>
      </div>
    </AsyncState>
  </div>
</template>
