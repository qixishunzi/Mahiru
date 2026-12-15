<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import { RefreshCw, Users } from '@lucide/vue'
import type { Plan, ResetPolicy } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { formatBytes, formatDate, formatLimitRate, formatRatio } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import StatusTag from '@/components/common/StatusTag.vue'
import { describeReset, validityMode } from './plan'

// One plan in the plans card view: what it gives (traffic, validity, reset,
// speed, devices), how many users hold it, and sync to existing holders.
// Clicking the card opens the plan editor.
const props = defineProps<{ plan: Plan & { users_count?: number } }>()
defineEmits<{ open: []; sync: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const tr = (k: string, p?: Record<string, unknown>) => (p ? t(k, p) : t(k))

const p = computed(() => props.plan)
const unlimited = computed(() => p.value.type === 'unlimited' || p.value.unlimited)
const traffic = computed(() => (unlimited.value ? t('plan.trafficUnlimited') : formatBytes(p.value.traffic_bytes ?? 0)))
const validity = computed(() => {
  const mode = validityMode(p.value as unknown as Record<string, unknown>)
  if (mode === 'permanent') return t('plan.validityMode.permanent')
  if (mode === 'fixed') return t('plan.until', { date: formatDate(p.value.fixed_expire_at) })
  return t('plan.durationDays', { n: p.value.duration_days ?? 0 })
})
const resetText = computed(() =>
  p.value.type === 'one_time' || p.value.type === 'permanent' ? t('plan.resetDesc.never') : describeReset(p.value.reset as ResetPolicy, tr),
)
const speed = computed(() =>
  !p.value.speed_up_bps && !p.value.speed_down_bps
    ? t('plan.unlimitedSpeed')
    : t('plan.speedValue', { up: formatLimitRate(p.value.speed_up_bps, '∞'), down: formatLimitRate(p.value.speed_down_bps, '∞') }),
)
const nodesText = computed(() => {
  const n = t('plan.card.nodes', { n: p.value.node_ids?.length ?? 0 })
  const g = p.value.node_group_ids?.length ?? 0
  return g ? `${n} + ${t('plan.card.groups', { n: g })}` : n
})
// only what differs from "no limit" is listed
const facts = computed(() => {
  const out: { label: string; value: string }[] = [
    { label: t('plan.columns.reset'), value: resetText.value },
    { label: t('plan.columns.speed'), value: speed.value },
  ]
  if (p.value.device_limit) out.push({ label: t('plan.card.devices'), value: String(p.value.device_limit) })
  if (p.value.conn_limit) out.push({ label: t('plan.card.conns'), value: String(p.value.conn_limit) })
  if (p.value.ratio_num && p.value.ratio_den && p.value.ratio_num !== p.value.ratio_den)
    out.push({ label: t('plan.columns.ratio'), value: formatRatio(p.value.ratio_num, p.value.ratio_den) })
  return out
})
</script>

<template>
  <div
    role="button"
    tabindex="0"
    class="m-panel flex w-full cursor-pointer flex-col gap-3 p-4 text-left transition-colors hover:border-line-strong"
    @click="$emit('open')"
    @keydown.enter.self="$emit('open')"
  >
    <div class="flex items-start justify-between gap-2">
      <div class="min-w-0">
        <div class="truncate text-[14.5px] font-semibold text-ink" :title="p.name">{{ p.name }}</div>
        <div class="mt-0.5 flex items-center gap-1.5 text-[12px] text-ink-3">
          <span>{{ enumLabel(p.type) }}</span>
          <template v-if="p.group_name">
            <span>·</span>
            <span class="truncate">{{ p.group_name }}</span>
          </template>
        </div>
      </div>
      <StatusTag v-if="p.status && p.status !== 'active'" :value="p.status" field="status" />
    </div>

    <div class="flex items-end justify-between gap-3">
      <div class="num text-[22px] font-semibold leading-none text-ink">{{ traffic }}</div>
      <div class="num pb-0.5 text-[13px] text-ink-2">{{ validity }}</div>
    </div>

    <p v-if="p.description" class="m-0 line-clamp-2 text-[12.5px] text-ink-2" :title="p.description">{{ p.description }}</p>

    <dl class="m-0 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-[12.5px]">
      <template v-for="f in facts" :key="f.label">
        <dt class="text-ink-3">{{ f.label }}</dt>
        <dd class="num m-0 truncate text-right text-ink-2">{{ f.value }}</dd>
      </template>
    </dl>

    <div class="mt-auto flex items-center justify-between gap-2 border-t border-line pt-2.5 text-[12px] text-ink-3">
      <span class="inline-flex min-w-0 items-center gap-1.5">
        <Users :size="13" class="flex-none" />
        <span class="truncate">{{ t('plan.card.users', { n: p.users_count ?? 0 }) }} · {{ nodesText }}</span>
      </span>
      <NButton v-if="auth.can('plans:write')" size="tiny" quaternary @click.stop="$emit('sync')">
        <template #icon><RefreshCw :size="12" /></template>
        {{ t('plan.sync') }}
      </NButton>
    </div>
  </div>
</template>
