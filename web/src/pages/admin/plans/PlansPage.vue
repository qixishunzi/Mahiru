<script setup lang="ts">
import { computed, h, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NModal, NRadio, NRadioButton, NRadioGroup, NSelect } from 'naive-ui'
import { RefreshCw } from '@lucide/vue'
import type { AutoLimitRule, NodeLimitOverride, Plan, PlanPermissions, ResetPolicy, ResourceRow } from '@/api/types'
import { billingApi, type PlanSyncMode } from '@/api/billing'
import { useMetaStore } from '@/stores/meta'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { formatBytes, formatDate, formatLimitRate, formatRatio } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import UnitInput from '@/components/resource/UnitInput.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import type { FormFieldContext, FormModel, ResourceOverrides } from '@/components/resource/types'
import ResetPolicyEditor from '@/components/billing/ResetPolicyEditor.vue'
import PermissionsEditor from '@/components/billing/PermissionsEditor.vue'
import RatioInput from '@/components/billing/RatioInput.vue'
import AutoLimitsEditor from '@/components/billing/AutoLimitsEditor.vue'
import ValidityInput from '@/components/billing/ValidityInput.vue'
import TrafficQuotaInput from '@/components/billing/TrafficQuotaInput.vue'
import PlanNodePicker from '@/components/billing/PlanNodePicker.vue'
import PlanCard from '@/components/billing/PlanCard.vue'
import { PLAN_TYPES, applyPlanType, defaultPermissions, defaultReset, describeReset, validityMode } from '@/components/billing/plan'

const { t } = useI18n()
const metaStore = useMetaStore()

/** Fields the backend declares for plans; custom editors only write these. */
const fields = ref<Set<string>>(new Set())
onMounted(async () => {
  const m = await metaStore.get('plans').catch(() => null)
  fields.value = new Set(m?.fields.map((f) => f.name) ?? [])
})

function onlyDeclared(patch: Record<string, unknown>): Record<string, unknown> {
  return Object.fromEntries(Object.entries(patch).filter(([k]) => fields.value.has(k)))
}

function apply(model: FormModel, patch: Record<string, unknown>) {
  Object.assign(model, onlyDeclared(patch))
}

const asPlan = (r: ResourceRow) => r as unknown as Plan
const tr = (k: string, p?: Record<string, unknown>) => (p ? t(k, p) : t(k))

function trafficText(p: Plan): string {
  if (p.type === 'unlimited' || p.unlimited) return t('plan.trafficUnlimited')
  return formatBytes(p.traffic_bytes ?? 0)
}

function validityText(p: Plan): string {
  const mode = validityMode(p as unknown as Record<string, unknown>)
  if (mode === 'permanent') return t('plan.validityMode.permanent')
  if (mode === 'fixed') return t('plan.until', { date: formatDate(p.fixed_expire_at) })
  return t('plan.durationDays', { n: p.duration_days ?? 0 })
}

function speedText(p: Plan): string {
  if (!p.speed_up_bps && !p.speed_down_bps) return t('plan.unlimitedSpeed')
  return t('plan.speedValue', { up: formatLimitRate(p.speed_up_bps, '∞'), down: formatLimitRate(p.speed_down_bps, '∞') })
}

// --- sync dialog ------------------------------------------------------------
const syncRow = ref<Plan | null>(null)
const syncShow = ref(false)
const syncMode = ref<PlanSyncMode>('existing')
const syncing = ref(false)
const syncModes: PlanSyncMode[] = ['existing', 'new_only']

function openSync(row: ResourceRow) {
  syncRow.value = asPlan(row)
  syncMode.value = 'existing'
  syncShow.value = true
}

async function submitSync() {
  if (!syncRow.value) return
  syncing.value = true
  try {
    const r = await billingApi.syncPlan(syncRow.value.id, syncMode.value)
    feedback.success(
      typeof r?.updated === 'number' && syncMode.value === 'existing' ? t('plan.syncedCount', { n: r.updated }) : t('plan.synced'),
    )
    syncShow.value = false
  } catch (e) {
    reportError(e)
  } finally {
    syncing.value = false
  }
}

const has = (k: string) => fields.value.has(k)
const page = ref<InstanceType<typeof ResourcePage> | null>(null)

const overrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 620,
  // cards by default; the admin can switch to the table (remembered)
  defaultView: 'card',
  card: (r) => h(PlanCard, { plan: asPlan(r), onOpen: () => page.value?.openEdit(r), onSync: () => openSync(r) }),
  defaults: () =>
    onlyDeclared({
      type: 'periodic',
      reset: defaultReset(),
      permissions: defaultPermissions(),
      ratio_num: 1,
      ratio_den: 1,
      duration_days: 30,
      permanent: false,
      unlimited: false,
      status: 'active',
    }),
  columnOrder: ['type', 'group_name'],
  columns: {
    name: { width: 180 },
    type: { width: 104 },
    group_name: { width: 120 },
  },
  extraColumns: [
    { key: 'traffic', title: t('plan.columns.traffic'), width: 120, render: (r) => h('span', { class: 'num' }, trafficText(asPlan(r))) },
    { key: 'validity', title: t('plan.columns.validity'), width: 140, render: (r) => h('span', { class: 'num' }, validityText(asPlan(r))) },
    {
      key: 'reset',
      title: t('plan.columns.reset'),
      width: 180,
      render: (r) => h('span', { class: 'text-ink-2' }, describeReset(asPlan(r).reset as ResetPolicy, tr)),
    },
    {
      key: 'speed',
      title: t('plan.columns.speed'),
      width: 190,
      render: (r) => h('span', { class: 'num text-ink-2' }, speedText(asPlan(r))),
    },
    {
      key: 'ratio',
      title: t('plan.columns.ratio'),
      width: 88,
      render: (r) => h('span', { class: 'num' }, formatRatio(asPlan(r).ratio_num, asPlan(r).ratio_den)),
    },
    { key: 'status', title: t('fields.status'), width: 104, render: (r) => h(StatusTag, { value: asPlan(r).status, field: 'status' }) },
  ],
  rowActions: [{ key: 'sync', label: t('plan.sync'), icon: RefreshCw, perm: 'plans:write', handler: (row) => openSync(row) }],
  afterSave: async (row, mode) => {
    if (mode !== 'edit') return
    const plan = row as unknown as Plan & { users_count?: number }
    const n = plan.users_count ?? 0
    if (n <= 0) return
    const ok = await confirmDialog({
      title: t('plan.syncAfterEditTitle'),
      content: t('plan.syncAfterEditBody', { n }),
      positiveText: t('plan.syncNow'),
      negativeText: t('plan.syncLater'),
    })
    if (!ok) return
    const r = await billingApi.syncPlan(plan.id, 'existing')
    feedback.success(typeof r?.updated === 'number' ? t('plan.syncedCount', { n: r.updated }) : t('plan.synced'))
    await page.value?.reload()
  },
  form: {
    type: {
      half: true,
      render: (ctx: FormFieldContext) =>
        h(NSelect, {
          value: (ctx.model.type as string) || null,
          options: (ctx.field.enum?.length ? ctx.field.enum : [...PLAN_TYPES]).map((v) => ({ label: enumLabel(v), value: v })),
          onUpdateValue: (v: string) => applyPlanType(ctx.model, v, fields.value),
        }),
    },
    traffic_bytes: {
      label: t('plan.columns.traffic'),
      help: t('plan.trafficHint'),
      render: (ctx: FormFieldContext) =>
        h(TrafficQuotaInput, {
          bytes: ctx.model.traffic_bytes as number | null,
          unlimited: ctx.model.unlimited as boolean | null,
          forced: ctx.model.type === 'unlimited',
          hasUnlimitedField: has('unlimited'),
          onPatch: (p: Record<string, unknown>) => apply(ctx.model, p),
        }),
    },
    unlimited: { hidden: () => has('traffic_bytes') },
    traffic_mode: {
      label: t('plan.trafficMode.label'),
      help: t('plan.trafficMode.help'),
      render: (ctx: FormFieldContext) =>
        h(
          NRadioGroup,
          { value: (ctx.model.traffic_mode as string) || 'both', onUpdateValue: (v: string) => apply(ctx.model, { traffic_mode: v }) },
          () => (['both', 'up', 'down'] as const).map((m) => h(NRadioButton, { value: m }, () => t(`plan.trafficMode.${m}`))),
        ),
    },
    duration_days: {
      label: t('plan.validity'),
      render: (ctx: FormFieldContext) =>
        h(ValidityInput, {
          durationDays: ctx.model.duration_days as number | null,
          fixedExpireAt: ctx.model.fixed_expire_at as string | null,
          permanent: ctx.model.permanent as boolean | null,
          fields: fields.value,
          onPatch: (p: Record<string, unknown>) => apply(ctx.model, p),
        }),
    },
    fixed_expire_at: { hidden: () => has('duration_days') },
    permanent: { hidden: () => has('duration_days') },
    speed_up_bps: {
      half: true,
      help: t('plan.zeroUnlimited'),
      render: (ctx: FormFieldContext) =>
        h(UnitInput, {
          kind: 'rate',
          zeroUnlimited: true,
          modelValue: (ctx.model.speed_up_bps as number) ?? 0,
          placeholder: t('common.unlimited'),
          'onUpdate:modelValue': (v: number | null) => apply(ctx.model, { speed_up_bps: v ?? 0 }),
        }),
    },
    speed_down_bps: {
      half: true,
      help: t('plan.zeroUnlimited'),
      render: (ctx: FormFieldContext) =>
        h(UnitInput, {
          kind: 'rate',
          zeroUnlimited: true,
          modelValue: (ctx.model.speed_down_bps as number) ?? 0,
          placeholder: t('common.unlimited'),
          'onUpdate:modelValue': (v: number | null) => apply(ctx.model, { speed_down_bps: v ?? 0 }),
        }),
    },
    device_limit: { help: t('plan.zeroUnlimited') },
    conn_limit: { help: t('plan.zeroUnlimited') },
    auto_limits: {
      label: t('autoLimit.title'),
      help: t('autoLimit.help'),
      render: (ctx: FormFieldContext) =>
        h(AutoLimitsEditor, {
          modelValue: (ctx.model.auto_limits as AutoLimitRule[] | null) ?? [],
          emptyHint: t('autoLimit.emptyPlan'),
          'onUpdate:modelValue': (v: AutoLimitRule[]) => apply(ctx.model, { auto_limits: v }),
        }),
    },
    node_ids: {
      render: (ctx: FormFieldContext) =>
        h(PlanNodePicker, {
          modelValue: (ctx.model.node_ids as string[] | null) ?? [],
          'onUpdate:modelValue': (v: string[]) => apply(ctx.model, { node_ids: v }),
          // 节点限速: ticked nodes can get their own limit
          limits: (ctx.model.node_limits as Record<string, NodeLimitOverride> | null) ?? {},
          'onUpdate:limits': (v: Record<string, NodeLimitOverride>) => apply(ctx.model, { node_limits: v }),
        }),
    },
    node_limits: { hidden: () => true },
    node_group_ids: {
      render: (ctx: FormFieldContext) =>
        h(RefSelect, {
          resource: 'node-groups',
          multiple: true,
          modelValue: (ctx.model.node_group_ids as string[] | null) ?? [],
          'onUpdate:modelValue': (v: string | string[] | null) => apply(ctx.model, { node_group_ids: Array.isArray(v) ? v : [] }),
        }),
    },
    reset: {
      hidden: (ctx: FormFieldContext) => ctx.model.type === 'one_time' || ctx.model.type === 'permanent',
      render: (ctx: FormFieldContext) =>
        h(ResetPolicyEditor, {
          modelValue: ctx.model.reset as ResetPolicy | null,
          'onUpdate:modelValue': (v: ResetPolicy) => apply(ctx.model, { reset: v }),
        }),
    },
    permissions: {
      render: (ctx: FormFieldContext) =>
        h(PermissionsEditor, {
          modelValue: ctx.model.permissions as PlanPermissions | null,
          'onUpdate:modelValue': (v: PlanPermissions) => apply(ctx.model, { permissions: v }),
        }),
    },
    ratio_num: {
      label: t('plan.columns.ratio'),
      render: (ctx: FormFieldContext) =>
        h(RatioInput, {
          num: ctx.model.ratio_num as number | null,
          den: ctx.model.ratio_den as number | null,
          onUpdate: (r: { num: number; den: number }) => apply(ctx.model, { ratio_num: r.num, ratio_den: r.den }),
        }),
    },
    ratio_den: { hidden: () => has('ratio_num') },
    // templates are chosen per subscription (订阅 page), not per plan
    template_id: { hidden: () => true },
  },
}))
</script>

<template>
  <div>
    <ResourcePage ref="page" resource="plans" :title="t('nav.items.plans')" :overrides="overrides" />

    <NModal
      v-model:show="syncShow"
      preset="card"
      :title="t('plan.syncTitle', { name: syncRow?.name ?? '' })"
      style="width: min(520px, calc(100vw - 32px))"
    >
      <NRadioGroup v-model:value="syncMode" class="w-full">
        <div class="flex flex-col gap-2">
          <label
            v-for="m in syncModes"
            :key="m"
            class="flex cursor-pointer gap-3 rounded-md border px-3 py-2.5"
            :class="syncMode === m ? 'border-brand bg-brand-softer' : 'border-line'"
          >
            <NRadio :value="m" />
            <span class="flex flex-col">
              <span class="text-[13.5px] font-medium">{{ t(`plan.syncMode.${m}`) }}</span>
              <span class="text-[12.5px] text-ink-3">{{ t(`plan.syncModeDesc.${m}`) }}</span>
            </span>
          </label>
        </div>
      </NRadioGroup>
      <div class="mt-5 flex justify-end gap-2">
        <NButton @click="syncShow = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="syncing" @click="submitSync">{{ t('common.confirm') }}</NButton>
      </div>
    </NModal>
  </div>
</template>
