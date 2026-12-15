<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { reportApi, type DayRange, type UserPeriod } from '@/api/report'
import { useAsync } from '@/composables/useAsync'
import { formatBytes, formatDateTime } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import UserPeriodBar from './UserPeriodBar.vue'

// 连接IP: which addresses a user connected from and when.
const props = defineProps<{ userId: string; period: UserPeriod; range: DayRange }>()
const emit = defineEmits<{ 'update:userId': [string]; 'update:period': [UserPeriod]; 'update:range': [DayRange] }>()
const { t } = useI18n()

const rep = useAsync((signal) => (props.userId ? reportApi.user(props.userId, props.period, props.range, signal) : Promise.resolve(null)), {
  keepData: true,
})
watch(
  () => [props.userId, props.period, props.range.from, props.range.to],
  () => void rep.run(),
)
const d = computed(() => (props.userId ? rep.data.value : null))
const ips = computed(() => d.value?.ips ?? [])
const v6 = computed(() => ips.value.filter((x) => x.ip.includes(':')).length)
// the timeline spans the report's days
const span = computed(() => {
  if (!d.value) return null
  const [fy, fm, fd] = d.value.from.split('-').map(Number)
  const [ty, tm, td] = d.value.to.split('-').map(Number)
  const a = new Date(fy!, fm! - 1, fd!).getTime()
  const b = new Date(ty!, tm! - 1, td! + 1).getTime()
  return { a, len: b - a }
})
const maxHours = computed(() => Math.max(...ips.value.map((x) => x.hours), 1))
function bar(first: string, last: string) {
  const s = span.value
  if (!s) return {}
  const l = Math.min(Math.max((new Date(first).getTime() - s.a) / s.len, 0), 1)
  const r = Math.min(Math.max((new Date(last).getTime() + 3_600_000 - s.a) / s.len, 0), 1)
  return { left: `${l * 100}%`, width: `${Math.max((r - l) * 100, 1.5)}%` }
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <UserPeriodBar
      :user-id="userId"
      :period="period"
      :range="range"
      @update:user-id="(v) => emit('update:userId', v)"
      @update:period="(v) => emit('update:period', v)"
      @update:range="(v) => emit('update:range', v)"
    />
    <div v-if="!userId" class="m-panel px-4 py-12 text-center text-[13px] text-ink-3">{{ t('rpt.pickUserFirst') }}</div>
    <AsyncState v-else :loading="rep.loading.value && !d" :error="rep.error.value" @retry="rep.run">
      <div v-if="d" class="flex flex-col gap-3">
        <div class="m-panel flex min-w-0 flex-col gap-1 px-3.5 py-3">
          <span class="text-[12.5px] text-ink-3">{{ t('rpt.ips.distinct') }}</span>
          <span class="num text-[22px] font-semibold leading-tight text-ink">{{ ips.length }}</span>
          <span class="text-[12px] text-ink-3">{{ t('rpt.ips.v4v6', { a: ips.length - v6, b: v6 }) }}</span>
        </div>
        <section class="m-panel p-4">
          <div class="text-[14px] font-semibold text-ink">{{ t('rpt.ips.timeline') }}</div>
          <div class="mb-3 text-[12px] text-ink-3">{{ t('rpt.ips.timelineHint') }}</div>
          <div v-if="!ips.length" class="py-6 text-center text-[12.5px] text-ink-3">{{ t('rpt.ips.none') }}</div>
          <ul v-else class="flex flex-col gap-2">
            <li
              v-for="x in ips"
              :key="x.ip"
              class="grid grid-cols-[minmax(0,9rem)_minmax(0,1fr)_3rem] items-center gap-2 text-[12px]"
              :title="`${formatDateTime(x.first)} — ${formatDateTime(x.last)} · ↑ ${formatBytes(x.up)} ↓ ${formatBytes(x.down)}`"
            >
              <span class="mono truncate text-ink-2">{{ x.ip }}</span>
              <span class="relative h-2.5 rounded-full bg-surface-2">
                <span class="absolute inset-y-0 rounded-full bg-brand" :style="{ ...bar(x.first, x.last), opacity: 0.35 + 0.65 * (x.hours / maxHours) }" />
              </span>
              <span class="num text-right text-ink-3">{{ t('rpt.ips.hours', { n: x.hours }) }}</span>
            </li>
          </ul>
        </section>
      </div>
    </AsyncState>
  </div>
</template>
