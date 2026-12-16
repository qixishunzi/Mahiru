<script setup lang="ts">
import { computed, h, ref, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCollapseTransition, NDropdown, type DropdownOption } from 'naive-ui'
import { Ban, CalendarPlus, ChevronRight, CirclePause, CirclePlay, CirclePlus, Ellipsis, Pencil, RotateCcw } from '@lucide/vue'
import type { EntitlementOverrides } from '@/api/types'
import { usersApi, type EntitlementAction, type EntitlementRow } from '@/api/users'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { daysUntil, formatBytes, formatLimitRate, formatRatio } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import MeterBar from '@/components/common/MeterBar.vue'
import RefLink from '@/components/common/RefLink.vue'
import { describeReset, normalizePermissions } from '@/components/billing/plan'
import { entitlementActions, entitlementUsage } from './entitlement'
import EntitlementAdjustDialog from './EntitlementAdjustDialog.vue'
import EntitlementEditDialog from './EntitlementEditDialog.vue'

const props = defineProps<{ ent: EntitlementRow; canWrite: boolean }>()
const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n()

const usage = computed(() => entitlementUsage(props.ent))
const name = computed(() => props.ent.plan_name || props.ent.snapshot?.name || props.ent.plan_id)
const expiresIn = computed(() => daysUntil(props.ent.expires_at))
const showSnapshot = ref(false)
const busy = ref(false)
const adjust = ref<'renew' | 'add-traffic' | null>(null)

const tr = (k: string, p?: Record<string, unknown>) => (p ? t(k, p) : t(k))
const actions = computed(() => (props.canWrite ? entitlementActions(props.ent.status) : []))

const ACTION_KEY: Record<EntitlementAction, string> = {
  renew: 'ent.action.renew',
  'add-traffic': 'ent.action.addTraffic',
  'reset-traffic': 'ent.action.resetTraffic',
  cancel: 'ent.action.cancel',
  suspend: 'ent.action.suspend',
  resume: 'ent.action.resume',
}

const ACTION_ICON: Record<EntitlementAction, Component> = {
  renew: CalendarPlus,
  'add-traffic': CirclePlus,
  'reset-traffic': RotateCcw,
  cancel: Ban,
  suspend: CirclePause,
  resume: CirclePlay,
}

const quick = computed<EntitlementAction[]>(() => actions.value.filter((a) => a === 'renew' || a === 'add-traffic' || a === 'resume').slice(0, 2))
const editing = ref(false)
const canEdit = computed(() => props.canWrite && props.ent.status !== 'cancelled')
const menu = computed<DropdownOption[]>(() => {
  const items: DropdownOption[] = actions.value
    .filter((a) => !quick.value.includes(a))
    .map((a) => ({
      key: a,
      label: t(ACTION_KEY[a]),
      icon: () => h(ACTION_ICON[a], { size: 15 }),
      props: a === 'cancel' ? { style: 'color: var(--m-danger)' } : undefined,
    }))
  if (canEdit.value) items.unshift({ key: 'edit', label: t('ent.edit'), icon: () => h(Pencil, { size: 15 }) })
  return items
})

function onMenu(key: string) {
  if (key === 'edit') editing.value = true
  else void run(key as EntitlementAction)
}

const CONFIRM: Partial<Record<EntitlementAction, string>> = {
  'reset-traffic': 'ent.confirm.resetTraffic',
  cancel: 'ent.confirm.cancel',
  suspend: 'ent.confirm.suspend',
  resume: 'ent.confirm.resume',
}

async function run(a: EntitlementAction) {
  if (a === 'renew' || a === 'add-traffic') {
    adjust.value = a
    return
  }
  const key = CONFIRM[a]
  if (key && !(await confirmDialog({ content: t(key), danger: a === 'cancel' }))) return
  busy.value = true
  try {
    await usersApi.entitlementAction(props.ent.id, a)
    feedback.success(t('ent.done'))
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

const snap = computed(() => props.ent.snapshot)
const perms = computed(() => normalizePermissions(snap.value?.permissions))
const overrideRows = computed(() => {
  const o: EntitlementOverrides = props.ent.overrides ?? {}
  const rows: [string, string][] = []
  if (o.speed_up_bps !== undefined && o.speed_up_bps !== null) rows.push([t('fields.speed_up_bps'), formatLimitRate(o.speed_up_bps, t('common.unlimited'))])
  if (o.speed_down_bps !== undefined && o.speed_down_bps !== null) rows.push([t('fields.speed_down_bps'), formatLimitRate(o.speed_down_bps, t('common.unlimited'))])
  if (o.device_limit !== undefined && o.device_limit !== null) rows.push([t('fields.device_limit'), String(o.device_limit || t('common.unlimited'))])
  if (o.conn_limit !== undefined && o.conn_limit !== null) rows.push([t('fields.conn_limit'), String(o.conn_limit || t('common.unlimited'))])
  if (o.node_ids?.length) rows.push([t('ent.nodesScope'), t('ent.nodesCount', { n: o.node_ids.length })])
  if ((o.ratio_den ?? 0) > 0) rows.push([t('plan.columns.ratio'), formatRatio(o.ratio_num ?? 0, o.ratio_den)])
  return rows
})

const noNodes = computed(() => !(snap.value?.node_ids?.length) && !(snap.value?.node_group_ids?.length))
const nodeScope = computed(() => {
  const n = snap.value?.node_ids?.length ?? 0
  const g = snap.value?.node_group_ids?.length ?? 0
  if (!n && !g) return t('ent.nodesNone')
  return [n ? t('ent.nodesCount', { n }) : '', g ? t('ent.groupsCount', { n: g }) : ''].filter(Boolean).join(' · ')
})

const expiryClass = computed(() => {
  const d = expiresIn.value
  if (d === null) return 'text-ink-2'
  if (d < 0) return 'text-bad'
  if (d <= 7) return 'text-warn'
  return 'text-ink-2'
})

</script>

<template>
  <article class="m-panel flex flex-col gap-3 p-4" :class="ent.status === 'cancelled' ? 'opacity-70' : ''">
    <header class="flex flex-wrap items-start justify-between gap-2">
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-2">
          <h3 class="m-0 truncate text-[15px] font-semibold">{{ name }}</h3>
          <StatusTag :value="ent.status" field="status" />
          <StatusTag v-if="ent.usable === false && ent.status === 'active'" value="warning" tone="warn" :label="t('ent.notUsable')" :dot="false" />
          <span class="rounded bg-surface-2 px-1.5 py-0.5 text-[11.5px] text-ink-2">{{ t('ent.priorityLabel', { n: ent.priority }) }}</span>
        </div>
        <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[12px] text-ink-3">
          <RefLink :id="ent.plan_id" resource="plans" :label="t('ent.planVersion', { v: ent.plan_version })" />
        </div>
      </div>
      <div v-if="actions.length || canEdit" class="flex items-center gap-1">
        <NButton v-for="a in quick" :key="a" size="small" secondary :disabled="busy" @click="run(a)">{{ t(ACTION_KEY[a]) }}</NButton>
        <NDropdown v-if="menu.length" trigger="click" :options="menu" placement="bottom-end" @select="onMenu">
          <NButton size="small" quaternary :loading="busy" :aria-label="t('common.more')">
            <template #icon><Ellipsis :size="15" /></template>
          </NButton>
        </NDropdown>
      </div>
    </header>

    <div>
      <div class="mb-1.5 flex flex-wrap items-baseline justify-between gap-2">
        <span class="num text-[18px] font-semibold tracking-tight">
          <template v-if="usage.unlimited">{{ t('ent.usedOnly', { used: formatBytes(usage.used) }) }}</template>
          <template v-else>{{ t('ent.ofLimit', { used: formatBytes(usage.used), limit: formatBytes(usage.limit) }) }}</template>
        </span>
        <span class="num text-[12.5px] text-ink-3">
          <template v-if="usage.unlimited">{{ t('ent.unlimited') }}</template>
          <template v-else>{{ t('ent.remaining', { v: formatBytes(usage.remaining) }) }}</template>
        </span>
      </div>
      <MeterBar v-if="!usage.unlimited" :value="usage.pct" />
      <div class="num mt-1 text-[12px] text-ink-3">{{ t('ent.upDown', { up: formatBytes(ent.used_up), down: formatBytes(ent.used_down) }) }}</div>
    </div>

    <dl class="m-0 grid grid-cols-2 gap-x-4 gap-y-2 text-[12.5px] sm:grid-cols-4">
      <div>
        <dt class="text-ink-3">{{ t('ent.starts') }}</dt>
        <dd class="m-0"><TimeText :value="ent.starts_at" mode="date" /></dd>
      </div>
      <div>
        <dt class="text-ink-3">{{ t('ent.expires') }}</dt>
        <dd class="m-0" :class="expiryClass">
          <template v-if="!ent.expires_at">{{ t('ent.noExpiry') }}</template>
          <template v-else>
            <TimeText :value="ent.expires_at" mode="date" />
            <span v-if="expiresIn !== null" class="ml-1 text-[11.5px]">
              {{ expiresIn >= 0 ? t('ent.daysLeft', { n: expiresIn }) : t('ent.daysAgo', { n: -expiresIn }) }}
            </span>
          </template>
        </dd>
      </div>
      <div>
        <dt class="text-ink-3">{{ t('ent.nextReset') }}</dt>
        <dd class="m-0">
          <TimeText v-if="ent.next_reset_at" :value="ent.next_reset_at" mode="date" />
          <span v-else class="text-ink-3">—</span>
        </dd>
      </div>
      <div>
        <dt class="text-ink-3">{{ t('plan.columns.reset') }}</dt>
        <dd class="m-0 text-ink-2">{{ describeReset(ent.reset, tr) }}</dd>
      </div>
    </dl>

    <div class="border-t border-line pt-2">
      <button
        type="button"
        class="flex items-center gap-1 text-[12.5px] text-ink-2 hover:text-ink"
        :aria-expanded="showSnapshot"
        @click="showSnapshot = !showSnapshot"
      >
        <ChevronRight :size="14" class="transition-transform" :class="showSnapshot ? 'rotate-90' : ''" />
        {{ t('ent.snapshot') }}
        <span v-if="overrideRows.length" class="ml-1 rounded bg-brand-soft px-1.5 text-[11px] text-brand-ink">{{ t('ent.overrides') }}</span>
      </button>
      <NCollapseTransition :show="showSnapshot">
        <div class="mt-2 grid grid-cols-1 gap-4 md:grid-cols-2">
          <dl class="m-kv">
            <dt>{{ t('fields.type') }}</dt>
            <dd>{{ enumLabel(snap?.type) || '—' }}</dd>
            <dt>{{ t('plan.columns.traffic') }}</dt>
            <dd class="num">{{ snap?.unlimited ? t('plan.trafficUnlimited') : formatBytes(snap?.traffic_bytes ?? 0) }}</dd>
            <dt>{{ t('plan.columns.speed') }}</dt>
            <dd class="num">
              {{
                !snap?.speed_up_bps && !snap?.speed_down_bps
                  ? t('plan.unlimitedSpeed')
                  : t('plan.speedValue', { up: formatLimitRate(snap?.speed_up_bps, '∞'), down: formatLimitRate(snap?.speed_down_bps, '∞') })
              }}
            </dd>
            <dt>{{ t('usr.columns.devices') }}</dt>
            <dd class="num">{{ snap?.device_limit || '∞' }} / {{ snap?.conn_limit || '∞' }}</dd>
            <dt>{{ t('ent.nodesScope') }}</dt>
            <dd :class="noNodes ? 'text-warn' : ''">{{ nodeScope }}</dd>
            <dt>{{ t('plan.columns.ratio') }}</dt>
            <dd class="num">{{ formatRatio(snap?.ratio_num, snap?.ratio_den) }}</dd>
          </dl>
          <div class="flex flex-col gap-3">
            <dl class="m-kv">
              <dt>{{ t('ent.permissions') }}</dt>
              <dd class="flex flex-col gap-0.5 text-[12.5px]">
                <span>{{ t('plan.perm.dedicated_exit') }}: {{ perms.dedicated_exit ? t('common.yes') : t('common.no') }}</span>
                <span>{{ t('plan.perm.chain_use') }}: {{ perms.chain_use ? t('common.yes') : t('common.no') }}</span>
                <span class="num">{{ t('plan.perm.self_forward_quota') }}: {{ perms.self_forward_quota }}</span>
                <span class="num">{{ t('plan.perm.self_route_node_quota') }}: {{ perms.self_route_node_quota }}</span>
                <span class="num">{{ t('plan.perm.external_import_quota') }}: {{ perms.external_import_quota }}</span>
              </dd>
            </dl>
            <div>
              <div class="m-eyebrow mb-1">{{ t('ent.overrides') }}</div>
              <dl v-if="overrideRows.length" class="m-kv">
                <template v-for="[k, v] in overrideRows" :key="k">
                  <dt>{{ k }}</dt>
                  <dd class="num">{{ v }}</dd>
                </template>
              </dl>
              <div v-else class="text-[12.5px] text-ink-3">{{ t('ent.noOverrides') }}</div>
            </div>
          </div>
        </div>
      </NCollapseTransition>
    </div>
    <p v-if="ent.remark" class="m-0 m-prewrap text-[12.5px] text-ink-2">{{ ent.remark }}</p>

    <EntitlementEditDialog v-if="editing" v-model:show="editing" :ent="ent" @saved="emit('changed')" />
    <EntitlementAdjustDialog
      v-if="adjust"
      :show="!!adjust"
      :mode="adjust"
      :entitlement-id="ent.id"
      :label="name"
      @update:show="(v: boolean) => (adjust = v ? adjust : null)"
      @done="emit('changed')"
    />
  </article>
</template>
