<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NFormItem, NInputNumber, NModal, NSelect } from 'naive-ui'
import { X } from '@lucide/vue'
import type { Node, NodeLimitOverride, User } from '@/api/types'
import type { EntitlementRow } from '@/api/users'
import { resourceApi } from '@/api/resources'
import { feedback, reportError } from '@/services/feedback'
import { formatLimitRate } from '@/utils/format'
import UnitInput from '@/components/resource/UnitInput.vue'
import FieldLabel from '@/components/common/FieldLabel.vue'
import NodeLimitFields from '@/components/billing/NodeLimitFields.vue'
import { countryFlag } from '@/components/network/display'
import { sortEntitlements } from './entitlement'

// 限速 of one user: the user's general limits (0 = the plans decide) and
// per-node limits above everything else (empty = inherit, 0 = unlimited).
// Order: user per node → user general → plan per node → plan general.
const props = defineProps<{ show: boolean; user: User | null; entitlements?: EntitlementRow[] | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [] }>()
const { t } = useI18n()

const up = ref(0)
const down = ref(0)
const conns = ref(0)
const devices = ref(0)
const rows = ref<{ id: string; v: NodeLimitOverride | undefined }[]>([])
const nodes = shallowRef<Node[]>([])
const saving = ref(false)

watch(
  () => props.show,
  async (s) => {
    if (!s || !props.user) return
    const u = props.user
    up.value = u.speed_up_bps
    down.value = u.speed_down_bps
    conns.value = u.conn_limit
    devices.value = u.device_limit
    rows.value = Object.entries(u.node_limits ?? {}).map(([id, v]) => ({ id, v: { ...v } }))
    try {
      nodes.value = (await resourceApi.all<Node>('nodes')).filter((n) => !n.owner_user_id)
    } catch (e) {
      reportError(e)
    }
  },
  { immediate: true },
)

const nodeName = computed(() => new Map(nodes.value.map((n) => [n.id, `${countryFlag(n.country_code) ?? ''} ${n.name}`.trim()])))
const planLimitSummary = computed(() => {
  const active = sortEntitlements((props.entitlements ?? []).filter((e) => e.status === 'active'))
  if (!active.length) return ''
  const pick = (fn: (e: EntitlementRow) => number) => {
    const vals = active.map(fn)
    return vals.some((v) => v <= 0) ? 0 : Math.max(...vals)
  }
  const pUp = pick((e) => e.overrides?.speed_up_bps ?? e.snapshot?.speed_up_bps ?? 0)
  const pDown = pick((e) => e.overrides?.speed_down_bps ?? e.snapshot?.speed_down_bps ?? 0)
  const pConn = pick((e) => e.overrides?.conn_limit ?? e.snapshot?.conn_limit ?? 0)
  const pDev = pick((e) => e.overrides?.device_limit ?? e.snapshot?.device_limit ?? 0)
  const parts: string[] = []
  if (pUp) parts.push(`↑ ${formatLimitRate(pUp)}`)
  if (pDown) parts.push(`↓ ${formatLimitRate(pDown)}`)
  if (pConn) parts.push(`${t('fields.conn_limit')} ${pConn}`)
  if (pDev) parts.push(`${t('fields.device_limit')} ${pDev}`)
  if (!parts.length) return ''
  return t('nlim.fromPlanSummary', { v: parts.join(' · ') })
})
const addOptions = computed(() =>
  nodes.value.filter((n) => !rows.value.some((r) => r.id === n.id)).map((n) => ({ value: n.id, label: nodeName.value.get(n.id) ?? n.id })),
)
const adding = ref<string | null>(null)
function add(id: string | null) {
  if (id) rows.value.push({ id, v: undefined })
  adding.value = null
}

async function save() {
  if (!props.user) return
  const node_limits: Record<string, NodeLimitOverride> = {}
  for (const r of rows.value) if (r.v) node_limits[r.id] = r.v
  saving.value = true
  try {
    await resourceApi.update('users', props.user.id, {
      speed_up_bps: up.value || 0,
      speed_down_bps: down.value || 0,
      conn_limit: conns.value || 0,
      device_limit: devices.value || 0,
      node_limits,
    })
    feedback.success(t('nlim.saved'))
    emit('saved')
    emit('update:show', false)
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('nlim.userTitle', { name: user?.username ?? '' })"
    style="width: min(600px, calc(100vw - 32px))"
    :bordered="false"
    @update:show="emit('update:show', $event)"
  >
    <div class="m-eyebrow mb-2"><FieldLabel :text="t('nlim.general')" :help="t('nlim.generalHint')" /></div>
    <div v-if="planLimitSummary" class="mb-3 rounded-md bg-surface-2 px-3 py-1.5 text-[12px] text-ink-2">{{ planLimitSummary }}</div>
    <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
      <NFormItem :label="t('fields.speed_up_bps')" :show-feedback="false" class="mb-2">
        <UnitInput
          kind="rate"
          zero-unlimited
          :model-value="up"
          :placeholder="t('nlim.fromPlan')"
          @update:model-value="(v: number | null) => (up = v ?? 0)"
        />
      </NFormItem>
      <NFormItem :label="t('fields.speed_down_bps')" :show-feedback="false" class="mb-2">
        <UnitInput
          kind="rate"
          zero-unlimited
          :model-value="down"
          :placeholder="t('nlim.fromPlan')"
          @update:model-value="(v: number | null) => (down = v ?? 0)"
        />
      </NFormItem>
      <NFormItem :show-feedback="false" class="mb-2">
        <template #label><FieldLabel :text="t('fields.conn_limit')" :help="t('nlim.connsHelp')" /></template>
        <NInputNumber
          :value="conns || null"
          :min="0"
          :precision="0"
          clearable
          :placeholder="t('nlim.fromPlan')"
          class="w-full"
          @update:value="(v: number | null) => (conns = v ?? 0)"
        />
      </NFormItem>
      <NFormItem :label="t('fields.device_limit')" :show-feedback="false" class="mb-2">
        <NInputNumber
          :value="devices || null"
          :min="0"
          :precision="0"
          clearable
          :placeholder="t('nlim.fromPlan')"
          class="w-full"
          @update:value="(v: number | null) => (devices = v ?? 0)"
        />
      </NFormItem>
    </div>
    <div class="m-eyebrow mb-1 mt-2"><FieldLabel :text="t('nlim.perNode')" :help="t('nlim.order')" /></div>
    <p class="m-0 mb-2 text-[12px] text-ink-3">{{ t('nlim.perNodeHint') }}</p>
    <div v-if="rows.length" class="mb-2 flex flex-col divide-y divide-line rounded-md border border-line">
      <div v-for="(r, i) in rows" :key="r.id" class="flex items-center gap-2 px-3 py-1.5">
        <span class="min-w-0 flex-1 truncate text-[13px]">{{ nodeName.get(r.id) ?? r.id }}</span>
        <NodeLimitFields :value="r.v" @update:value="(v) => (r.v = v)" />
        <NButton size="tiny" quaternary circle :aria-label="t('common.remove')" @click="rows.splice(i, 1)">
          <template #icon><X :size="14" /></template>
        </NButton>
      </div>
    </div>
    <NSelect
      :value="adding"
      :options="addOptions"
      filterable
      size="small"
      :placeholder="t('nlim.addNode')"
      @update:value="(v: string | null) => add(v)"
    />

    <div class="mt-4 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
      <NButton type="primary" :loading="saving" @click="save">{{ t('common.save') }}</NButton>
    </div>
  </NModal>
</template>
