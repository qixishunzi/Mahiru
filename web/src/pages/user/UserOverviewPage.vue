<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton } from 'naive-ui'
import { QrCode } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import { useUserAuthStore } from '@/stores/userAuth'
import { useUiStore } from '@/stores/ui'
import { useAsync } from '@/composables/useAsync'
import { daysUntil, formatBytes, formatDate, parseDate } from '@/utils/format'
import { LazyChart } from '@/components/charts/LazyChart'
import { timeSeriesOption, toPairs } from '@/components/charts/options'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatCard from '@/components/common/StatCard.vue'
import RangeSelect from '@/components/common/RangeSelect.vue'
import CopyText from '@/components/common/CopyText.vue'
import QrCodeDialog from '@/components/common/QrCodeDialog.vue'
import EntitlementCard from '@/components/user/EntitlementCard.vue'
import FieldLabel from '@/components/common/FieldLabel.vue'

const { t } = useI18n()
const ua = useUserAuthStore()
const ui = useUiStore()

const ents = useAsync((s) => ucApi.entitlements(s))
const nodes = useAsync((s) => ucApi.nodes(s))
const subs = useAsync((s) => ucApi.subscriptions(s))

const range = ref('30d')
const RANGE_DAYS: Record<string, number> = { '7d': 7, '30d': 30, '90d': 90 }
// Reuse the initial 30d traffic fetch for the billed stat card and cache it
// so switching the chart to 7d/90d preserves the 30-day billed total.
const cachedBilled30 = ref<number | null>(null)
const traffic = useAsync(
  async (s) => {
    const curRange = range.value
    const days = RANGE_DAYS[curRange] ?? 30
    const from = new Date(Date.now() - days * 86400000).toISOString()
    const points = await ucApi.traffic({ bucket: days <= 7 ? 'hour' : 'day', from }, s)
    if (curRange === '30d') {
      cachedBilled30.value = points.reduce((a, p) => a + (p.billed || 0), 0)
    }
    return points
  },
  { keepData: true },
)
watch(range, (next) => {
  if (next !== '30d' && cachedBilled30.value === null) {
    const from = new Date(Date.now() - 30 * 86400000).toISOString()
    void ucApi
      .traffic({ bucket: 'day', from })
      .then((pts) => {
        if (cachedBilled30.value === null) cachedBilled30.value = pts.reduce((a, p) => a + (p.billed || 0), 0)
      })
      .catch(() => undefined)
  }
  void traffic.run()
})

const sortedEnts = computed(() =>
  [...(ents.data.value ?? [])].sort((a, b) => Number(b.usable ?? false) - Number(a.usable ?? false) || a.priority - b.priority),
)
const usable = computed(() => (ents.data.value ?? []).filter((e) => e.usable))
const remainingText = computed(() => {
  if (!ents.data.value) return null
  if (usable.value.some((e) => e.unlimited)) return t('uc.overview.unlimited')
  const sum = usable.value.reduce((acc, e) => acc + Math.max(0, e.remaining ?? e.traffic_limit - e.used_up - e.used_down), 0)
  return formatBytes(sum)
})
const nextExpiry = computed(() => {
  const dates = usable.value.map((e) => parseDate(e.expires_at)).filter((d): d is Date => !!d)
  if (!dates.length) return null
  return new Date(Math.min(...dates.map((d) => d.getTime())))
})
const nextExpiryDays = computed(() => (nextExpiry.value ? daysUntil(nextExpiry.value) : null))
const healthyNodes = computed(() => (nodes.data.value ?? []).filter((n) => n.health === 'healthy' && !n.maintenance).length)
const billedTotal = computed(() => cachedBilled30.value)

const chartOption = computed(() =>
  timeSeriesOption(
    ui.themeMode,
    [
      { name: t('common.down'), data: toPairs(traffic.data.value, (p) => p.down), slot: 0, area: true },
      { name: t('common.up'), data: toPairs(traffic.data.value, (p) => p.up), slot: 1 },
    ],
    (v) => formatBytes(v, 1),
  ),
)
const trafficEmpty = computed(() => !!traffic.data.value && traffic.data.value.every((p) => !p.up && !p.down))

const firstSub = computed(() => subs.data.value?.[0] ?? null)
const firstSubUrl = computed(() => (firstSub.value ? firstSub.value.short_url || firstSub.value.url : ''))
const qrShow = ref(false)
</script>

<template>
  <div>
    <PageHeader :title="t('uc.overview.greeting', { name: ua.user?.username ?? '' })" />
    <div class="flex flex-col gap-5">
      <NAlert v-if="ua.trafficMonitor" type="info" :show-icon="false">{{ t('uc.overview.trafficMonitorNotice') }}</NAlert>

      <section class="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <StatCard :label="t('uc.overview.statRemaining')" :value="remainingText" :loading="ents.loading.value && !ents.data.value">
          <span v-if="ents.data.value">{{ t('uc.overview.statRemainingHint', { n: usable.length }) }}</span>
        </StatCard>
        <StatCard
          :label="t('uc.overview.statExpiry')"
          :value="ents.data.value ? (nextExpiry ? formatDate(nextExpiry) : usable.length ? t('uc.overview.noExpiry') : '—') : null"
          :loading="ents.loading.value && !ents.data.value"
        >
          <span v-if="nextExpiryDays !== null" :class="nextExpiryDays <= 7 ? 'text-warn' : ''">
            {{ nextExpiryDays < 0 ? t('uc.overview.expiredDays', { n: -nextExpiryDays }) : t('uc.overview.daysLeft', { n: nextExpiryDays }) }}
          </span>
        </StatCard>
        <StatCard
          :label="t('uc.overview.statNodes')"
          :value="nodes.data.value ? nodes.data.value.length : null"
          :loading="nodes.loading.value && !nodes.data.value"
          :to="{ name: 'user-nodes' }"
        >
          <span v-if="nodes.data.value">{{ t('uc.overview.statNodesHint', { n: healthyNodes }) }}</span>
        </StatCard>
        <StatCard
          :label="t('uc.overview.statBilled')"
          :value="billedTotal === null ? null : formatBytes(billedTotal)"
          :hint="t('time.30d')"
          :loading="traffic.loading.value && billedTotal === null"
        />
      </section>

      <div class="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <section class="m-panel p-5 lg:col-span-2">
          <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
            <h2 class="m-0 text-[15px] font-semibold text-ink">{{ t('uc.overview.trafficTrend') }}</h2>
            <RangeSelect v-model="range" :options="['7d', '30d', '90d']" />
          </div>
          <AsyncState
            :loading="traffic.loading.value && !traffic.data.value"
            :error="traffic.error.value"
            :empty="trafficEmpty"
            :empty-title="t('uc.overview.trafficEmpty')"
            empty-hint=""
            path="/api/v1/user/traffic/series"
            compact
            @retry="traffic.run"
          >
            <LazyChart :option="chartOption" height="240px" />
          </AsyncState>
        </section>

        <div class="flex flex-col gap-4">
          <section class="m-panel p-5">
            <div class="mb-3 flex items-center justify-between gap-2">
              <h2 class="m-0 text-[15px] font-semibold text-ink"><FieldLabel :text="t('uc.overview.quickSub')" :help="t('uc.subs.keepSecret')" /></h2>
              <RouterLink :to="{ name: 'user-subscriptions' }" class="m-link text-[12.5px]">{{ t('uc.overview.manageSubs') }}</RouterLink>
            </div>
            <AsyncState
              :loading="subs.loading.value && !subs.data.value"
              :error="subs.error.value"
              :empty="!!subs.data.value && !firstSub"
              :empty-title="t('uc.subs.noSubs')"
              :empty-hint="t('uc.subs.noSubsHint')"
              path="/api/v1/user/subscriptions"
              compact
              @retry="subs.run"
            >
              <template v-if="firstSub">
                <div class="rounded-md border border-line bg-surface-2 px-3 py-2 text-[12px]">
                  <CopyText :text="firstSubUrl" truncate />
                </div>
                <div class="mt-3 flex items-center justify-end gap-2">
                  <NButton size="small" secondary @click="qrShow = true">
                    <template #icon><QrCode :size="15" /></template>
                    {{ t('uc.subs.qr') }}
                  </NButton>
                </div>
                <QrCodeDialog v-model:show="qrShow" :text="firstSubUrl" :title="firstSub.name" />
              </template>
            </AsyncState>
          </section>

          <section>
            <h2 class="m-0 mb-3 text-[15px] font-semibold text-ink">{{ t('uc.overview.plans') }}</h2>
            <AsyncState
              :loading="ents.loading.value && !ents.data.value"
              :error="ents.error.value"
              :empty="!!ents.data.value && !ents.data.value.length"
              :empty-title="t('uc.overview.noPlans')"
              :empty-hint="t('uc.overview.noPlansHint')"
              path="/api/v1/user/entitlements"
              :class="ents.data.value?.length ? '' : 'm-panel'"
              compact
              @retry="ents.run"
            >
              <div class="flex flex-col gap-3">
                <EntitlementCard v-for="e in sortedEnts" :key="e.id" :ent="e" />
              </div>
            </AsyncState>
          </section>
        </div>
      </div>
    </div>
  </div>
</template>
