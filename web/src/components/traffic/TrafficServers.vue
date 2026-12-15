<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NRadioButton, NRadioGroup } from 'naive-ui'
import { reportApi, type DayRange, type ServerReportRow } from '@/api/report'
import { useAsync } from '@/composables/useAsync'
import { useUiStore } from '@/stores/ui'
import { palettes } from '@/theme/palette'
import { formatBytes } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import AppDialog from '@/components/common/AppDialog.vue'
import FieldLabel from '@/components/common/FieldLabel.vue'
import { LazyChart } from '@/components/charts/LazyChart'
import { donutOption, stackedBarsOption } from '@/components/charts/options'
import ReportRange from './ReportRange.vue'
import RankList from './RankList.vue'
import { PARTS, partColor, presetRange, rangeDays, share, type Part } from './report'

// 按服务器: what each server's network moved and what it was.
const { t } = useI18n()
const ui = useUiStore()
const range = ref<DayRange>(presetRange('30d'))
const rep = useAsync((signal) => reportApi.servers(range.value, signal), { keepData: true })
watch(range, () => void rep.reload())
const data = computed(() => rep.data.value)
const total = computed(() => data.value?.total)
const days = computed(() => rangeDays(range.value))

const split = ref<'parts' | 'servers'>('parts')
const fmt = (v: number) => formatBytes(v, 1)
const dailyOption = computed(() => {
  const d = data.value
  if (!d) return null
  const labels = d.days.map((x) => x.day)
  if (split.value === 'parts') {
    return stackedBarsOption(
      ui.themeMode,
      labels,
      PARTS.map((p) => ({ name: t(`rpt.part.${p}`), data: d.days.map((x) => x[p]), color: partColor(ui.themeMode, p) })),
      fmt,
    )
  }
  const pal = palettes[ui.themeMode]
  const top = d.servers.slice(0, 4)
  const rest = d.servers.slice(4)
  const series = top.map((s, i) => ({ name: s.name, data: s.days.map((x) => x.iface), color: pal.series[i]! }))
  if (rest.length)
    series.push({ name: t('rpt.others'), data: labels.map((_, i) => rest.reduce((a, s) => a + (s.days[i]?.iface ?? 0), 0)), color: pal.borderStrong })
  return stackedBarsOption(ui.themeMode, labels, series, fmt)
})
const donut = computed(() =>
  total.value
    ? donutOption(
        ui.themeMode,
        PARTS.map((p) => ({ name: t(`rpt.part.${p}`), value: total.value![p], color: partColor(ui.themeMode, p) })),
        fmt,
      )
    : null,
)
const quota = computed(() => {
  const withQuota = (data.value?.servers ?? []).filter((s) => s.quota_bytes > 0)
  const left = withQuota.reduce((a, s) => a + Math.max(s.quota_bytes - s.quota_used, 0), 0)
  return { n: withQuota.length, left }
})
const topServers = computed(() => (data.value?.servers ?? []).filter((s) => s.parts.iface > 0).slice(0, 6))

const open = ref<ServerReportRow | null>(null)
const openShow = ref(false)
function show(s: ServerReportRow) {
  open.value = s
  openShow.value = true
}
const openOption = computed(() =>
  open.value
    ? stackedBarsOption(
        ui.themeMode,
        open.value.days.map((x) => x.day),
        PARTS.map((p) => ({ name: t(`rpt.part.${p}`), data: open.value!.days.map((x) => x[p]), color: partColor(ui.themeMode, p) })),
        fmt,
      )
    : null,
)
const tiles = computed<{ part: Part | 'iface'; help?: string }[]>(() => [
  { part: 'iface' },
  { part: 'node' },
  { part: 'link', help: t('rpt.help.link') },
  { part: 'forward', help: t('rpt.help.forward') },
  { part: 'probe', help: t('rpt.help.probe') },
  { part: 'other', help: t('rpt.help.other') },
])
</script>

<template>
  <div class="flex flex-col gap-4">
    <ReportRange v-model="range" />
    <AsyncState :loading="rep.loading.value && !data" :error="rep.error.value" @retry="rep.run">
      <div v-if="data && total" class="flex flex-col gap-4">
        <div class="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
          <div
            v-for="tile in tiles"
            :key="tile.part"
            class="m-panel flex min-w-0 flex-col gap-1.5 px-4 py-3.5"
            :class="tile.part === 'iface' ? 'col-span-2 lg:col-span-2' : ''"
          >
            <span class="flex items-center gap-1.5 text-[12.5px] text-ink-3">
              <span v-if="tile.part !== 'iface'" class="h-2.5 w-2.5 flex-none rounded-sm" :style="{ background: partColor(ui.themeMode, tile.part) }" />
              <FieldLabel :text="tile.part === 'iface' ? t('rpt.ifaceRange') : t(`rpt.part.${tile.part}`)" :help="tile.help" />
            </span>
            <span class="num text-[20px] font-semibold leading-tight text-ink">{{ fmt(total[tile.part]) }}</span>
            <span class="num text-[12px] text-ink-3">{{
              tile.part === 'iface' ? t('rpt.dailyAvg', { v: fmt(total.iface / days) }) : share(total[tile.part], total.iface)
            }}</span>
          </div>
          <div class="m-panel flex min-w-0 flex-col gap-1.5 px-4 py-3.5">
            <span class="text-[12.5px] text-ink-3">{{ t('rpt.balance') }}</span>
            <span class="num text-[20px] font-semibold leading-tight text-ink">{{ quota.n ? fmt(quota.left) : '—' }}</span>
            <span class="text-[12px] text-ink-3">{{ quota.n ? t('rpt.balanceHint', { n: quota.n }) : t('rpt.noQuota') }}</span>
          </div>
        </div>

        <section class="m-panel p-5">
          <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
            <div>
              <span class="text-[14px] font-semibold text-ink">{{ t('rpt.daily') }}</span>
              <span class="ml-2 text-[12px] text-ink-3">{{ t('rpt.dailyHint') }}</span>
            </div>
            <NRadioGroup v-model:value="split" size="small">
              <NRadioButton value="parts">{{ t('rpt.split') }}</NRadioButton>
              <NRadioButton value="servers">{{ t('rpt.byServer') }}</NRadioButton>
            </NRadioGroup>
          </div>
          <LazyChart v-if="dailyOption" :option="dailyOption" height="260px" />
        </section>

        <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <section class="m-panel p-5">
            <div class="mb-3 text-[14px] font-semibold text-ink">{{ t('rpt.composition') }}</div>
            <div class="flex items-center gap-4">
              <div class="relative w-[150px] flex-none">
                <LazyChart v-if="donut" :option="donut" height="150px" />
                <div class="pointer-events-none absolute inset-0 grid place-items-center text-center">
                  <div>
                    <div class="text-[11px] text-ink-3">{{ t('rpt.rangeTotal') }}</div>
                    <div class="num text-[13px] font-semibold text-ink">{{ fmt(total.iface) }}</div>
                  </div>
                </div>
              </div>
              <ul class="flex min-w-0 flex-1 flex-col gap-1.5 text-[12.5px]">
                <li v-for="p in PARTS" :key="p" class="flex items-center gap-2">
                  <span class="h-2.5 w-2.5 flex-none rounded-sm" :style="{ background: partColor(ui.themeMode, p) }" />
                  <span class="min-w-0 flex-1 truncate text-ink-2">{{ t(`rpt.part.${p}`) }}</span>
                  <span class="num text-ink-3">{{ share(total[p], total.iface) }}</span>
                </li>
              </ul>
            </div>
          </section>
          <section class="m-panel p-5">
            <div class="mb-3 text-[14px] font-semibold text-ink">{{ t('rpt.topServers') }}</div>
            <RankList :items="topServers.map((s) => ({ id: s.id, name: s.name, value: s.parts.iface }))" :total="total.iface" @pick="(id) => show(data!.servers.find((s) => s.id === id)!)" />
          </section>
        </div>

        <section class="m-panel overflow-hidden">
          <div class="px-5 pt-5">
            <div class="text-[14px] font-semibold text-ink">{{ t('rpt.serverTable') }}</div>
            <div class="text-[12px] text-ink-3">{{ t('rpt.serverTableHint') }}</div>
          </div>
          <ul class="mt-2 divide-y divide-line">
            <li v-for="s in data.servers" :key="s.id">
              <button type="button" class="flex w-full items-center gap-3 px-5 py-3 text-left hover:bg-surface-2" @click="show(s)">
                <span class="min-w-0 flex-1">
                  <span class="block truncate text-[13px] font-medium text-ink">{{ s.name }}</span>
                  <span v-if="s.deleted" class="text-[11.5px] text-ink-3">{{ t('rpt.deleted') }}</span>
                  <span v-else class="num text-[11.5px] text-ink-3"
                    >{{ t('rpt.part.node') }} {{ fmt(s.parts.node) }} · {{ t('rpt.part.other') }} {{ fmt(s.parts.other) }}</span
                  >
                </span>
                <span class="flex flex-none flex-col items-end">
                  <span class="num text-[13px] font-medium text-ink">{{ fmt(s.parts.iface) }}</span>
                  <span class="num text-[11.5px] text-ink-3">{{
                    s.quota_bytes > 0 ? `${fmt(s.quota_used)} / ${fmt(s.quota_bytes)}` : t('rpt.unlimited')
                  }}</span>
                </span>
              </button>
            </li>
          </ul>
        </section>
      </div>
    </AsyncState>

    <AppDialog v-model:show="openShow" :title="open?.name ?? ''" :width="760">
      <div v-if="open" class="flex flex-col gap-4">
        <div class="grid grid-cols-2 gap-2 text-[12.5px] sm:grid-cols-3">
          <div v-for="p in ['iface', ...PARTS] as const" :key="p" class="rounded-md bg-surface-2 px-3 py-2">
            <div class="text-ink-3">{{ p === 'iface' ? t('rpt.ifaceRange') : t(`rpt.part.${p}`) }}</div>
            <div class="num text-[14px] font-semibold text-ink">{{ fmt(open.parts[p]) }}</div>
          </div>
        </div>
        <LazyChart v-if="openOption" :option="openOption" height="220px" />
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div>
            <div class="mb-1.5 text-[13px] font-semibold text-ink">{{ t('rpt.nodeRank') }}</div>
            <RankList :items="open.nodes.map((n) => ({ id: n.id, name: n.name || n.id, value: n.up + n.down }))" :total="open.parts.node" />
          </div>
          <div>
            <div class="mb-1.5 text-[13px] font-semibold text-ink">{{ t('rpt.userRank') }}</div>
            <RankList :items="open.users.map((u) => ({ id: u.id, name: u.name || u.id, value: u.up + u.down }))" :total="open.parts.node" />
          </div>
        </div>
      </div>
    </AppDialog>
  </div>
</template>
