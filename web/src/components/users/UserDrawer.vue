<script setup lang="ts">
import { computed, h, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NDropdown, NTabPane, NTabs, type DropdownOption } from 'naive-ui'
import { Ellipsis, Gauge, KeyRound, Plus } from '@lucide/vue'
import UserLimitDialog from './UserLimitDialog.vue'
import type { ResourceMeta, ResourceRow, User } from '@/api/types'
import type { EntitlementRow } from '@/api/users'
import { usersApi } from '@/api/users'
import { useAuthStore } from '@/stores/auth'
import { useMetaStore } from '@/stores/meta'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { formatBytes, formatDate, formatLimitRate, formatRatio } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import StatCard from '@/components/common/StatCard.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import RangeSelect from '@/components/common/RangeSelect.vue'
import ResourceForm from '@/components/resource/ResourceForm.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'
import RatioInput from '@/components/billing/RatioInput.vue'
import SubscriptionsTable from '@/components/billing/SubscriptionsTable.vue'
import LedgerTable from '@/components/billing/LedgerTable.vue'
import TrafficChart from '@/components/billing/TrafficChart.vue'
import { useTrafficSeries } from '@/components/billing/useTraffic'
import { TRAFFIC_RANGES, rangeToWindow, summarizeSeries } from '@/components/billing/traffic'
import EntitlementCard from './EntitlementCard.vue'
import AssignPlanDialog from './AssignPlanDialog.vue'
import ResetPasswordDialog from './ResetPasswordDialog.vue'
import BanDialog from './BanDialog.vue'
import UserNodesPanel from './UserNodesPanel.vue'
import TelegramBind from './TelegramBind.vue'
import { sortEntitlements, summarizeEntitlements } from './entitlement'
import AppDialog from '@/components/common/AppDialog.vue'

// One user in a drawer over the user table: overview, plans (entitlements),
// subscriptions, traffic, node credentials and settings.
const props = defineProps<{ show: boolean; userId: string | null; tab: string }>()
const emit = defineEmits<{ 'update:show': [boolean]; 'update:tab': [string]; changed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const metaStore = useMetaStore()
const { isMobile } = useBreakpoint()

const canWrite = computed(() => auth.can('users:write'))
const user = shallowRef<User | null>(null)
const ents = shallowRef<EntitlementRow[] | null>(null)
const loading = ref(false)
const error = shallowRef<unknown>(null)
const entsLoading = ref(false)
const entsError = shallowRef<unknown>(null)
const meta = shallowRef<ResourceMeta | null>(null)
const fields = computed(() => new Set(meta.value?.fields.map((f) => f.name) ?? []))

async function loadUser() {
  if (!props.userId) return
  loading.value = true
  error.value = null
  try {
    user.value = await usersApi.get(props.userId)
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}
async function loadEnts() {
  if (!props.userId) return
  entsLoading.value = true
  entsError.value = null
  try {
    ents.value = await usersApi.entitlements(props.userId)
  } catch (e) {
    entsError.value = e
  } finally {
    entsLoading.value = false
  }
}

watch(
  () => [props.show, props.userId] as const,
  ([show, id]) => {
    if (!show || !id) return
    user.value = null
    ents.value = null
    void loadUser()
    void loadEnts()
    if (!meta.value) void metaStore.get('users').then((m) => (meta.value = m)).catch(() => null)
  },
  { immediate: true },
)

const u = computed(() => user.value)
const sorted = computed(() => sortEntitlements(ents.value ?? []))
const summary = computed(() => summarizeEntitlements(ents.value ?? []))

const tabs = computed(() => {
  const out = [
    { name: 'overview', label: t('usr.drawer.tabOverview') },
    { name: 'plans', label: t('usr.drawer.tabPlans') },
  ]
  if (auth.can('subscriptions:read')) out.push({ name: 'subscriptions', label: t('usr.tabs.subscriptions') })
  if (auth.can('traffic:read')) out.push({ name: 'traffic', label: t('usr.tabs.traffic') })
  if (auth.can('users:credentials')) out.push({ name: 'nodes', label: t('usr.drawer.tabNodes') })
  if (canWrite.value) out.push({ name: 'settings', label: t('usr.drawer.tabSettings') })
  return out
})
const activeTab = computed(() => (tabs.value.some((x) => x.name === props.tab) ? props.tab : 'overview'))

// --- actions -----------------------------------------------------------------
const pwShow = ref(false)
const limitShow = ref(false)
const banShow = ref(false)
const assignShow = ref(false)
const busy = ref(false)

function setUser(x: User) {
  user.value = x
  emit('changed')
}

async function patchStatus(status: string, confirmKey: string) {
  if (!u.value) return
  if (!(await confirmDialog({ content: t(confirmKey, { name: u.value.username }), danger: status === 'disabled' }))) return
  busy.value = true
  try {
    const patch: Record<string, unknown> = { status }
    if (status === 'active' && fields.value.has('banned_reason')) patch.banned_reason = ''
    setUser(await usersApi.update(u.value.id, patch))
    feedback.success(t('usr.done.statusChanged'))
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

async function dangerAction(kind: 'resetSubscription' | 'rotateCredentials') {
  if (!u.value) return
  if (!(await confirmDialog({ content: t(`usr.confirm.${kind}`), danger: true }))) return
  busy.value = true
  try {
    if (kind === 'resetSubscription') {
      await usersApi.resetSubscription(u.value.id)
      feedback.success(t('usr.done.resetSubscription'))
    } else {
      const r = await usersApi.rotateCredentials(u.value.id)
      feedback.success(typeof r?.rotated === 'number' ? t('usr.done.rotatedCount', { n: r.rotated }) : t('usr.done.rotateCredentials'))
    }
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

const moreOptions = computed<DropdownOption[]>(() => {
  const s = u.value?.status
  const opts: DropdownOption[] = [
    { key: 'resetSubscription', label: t('usr.actions.resetSubscription') },
    { key: 'rotateCredentials', label: t('usr.actions.rotateCredentials') },
    { type: 'divider', key: 'd1' },
  ]
  if (s === 'active') opts.push({ key: 'disable', label: t('usr.actions.disable') })
  if (s === 'disabled') opts.push({ key: 'enable', label: t('usr.actions.enable') })
  if (s === 'banned') opts.push({ key: 'unban', label: t('usr.actions.unban') })
  else opts.push({ key: 'ban', label: t('usr.actions.ban'), props: { style: 'color: var(--m-danger)' } })
  return opts
})

function onMore(key: string) {
  switch (key) {
    case 'resetSubscription':
    case 'rotateCredentials':
      void dangerAction(key)
      break
    case 'disable':
      void patchStatus('disabled', 'usr.confirm.disable')
      break
    case 'enable':
      void patchStatus('active', 'usr.confirm.enable')
      break
    case 'unban':
      void patchStatus('active', 'usr.confirm.unban')
      break
    case 'ban':
      banShow.value = true
      break
  }
}

// --- traffic -------------------------------------------------------------------
const range = ref('7d')
const series = useTrafficSeries(() =>
  props.show && activeTab.value === 'traffic' && props.userId ? { dim: 'user', id: props.userId, ...rangeToWindow(range.value) } : null,
)
const seriesSummary = computed(() => summarizeSeries(series.data.value))

// an administrator's own account reaches every node without a plan
const isAdmin = computed(() => !!u.value?.admin_id)
const expiresText = computed(() => {
  if (isAdmin.value && summary.value.active === 0) return t('usr.stats.neverExpires')
  const e = summary.value.expiresAt
  if (e === null) return t('usr.stats.noActive')
  if (e === 'never') return t('usr.stats.neverExpires')
  return formatDate(e)
})

const limitsRows = computed(() => {
  const x = u.value
  if (!x) return []
  const inherit = t('usr.inheritPlan')
  return [
    [t('fields.speed_up_bps'), x.speed_up_bps ? formatLimitRate(x.speed_up_bps) : inherit],
    [t('fields.speed_down_bps'), x.speed_down_bps ? formatLimitRate(x.speed_down_bps) : inherit],
    [t('fields.device_limit'), x.device_limit ? String(x.device_limit) : inherit],
    [t('fields.conn_limit'), x.conn_limit ? String(x.conn_limit) : inherit],
    [t('usr.columns.ratio'), formatRatio(x.ratio_num, x.ratio_den)],
  ]
})
// 节点限速: the user's own per-node limits (empty field = inherit, 0 = unlimited)
const nodeLimitCount = computed(() => Object.keys(u.value?.node_limits ?? {}).length)

const userRow = computed(() => (u.value as unknown as ResourceRow) ?? null)

// Edit form: the ratio as one fraction input; a user cannot be its own parent.
const editOverrides = computed<ResourceOverrides>(() => ({
  form: {
    ratio_num: {
      label: t('usr.columns.ratio'),
      render: (ctx: FormFieldContext) =>
        h(RatioInput, {
          num: ctx.model.ratio_num as number | null,
          den: ctx.model.ratio_den as number | null,
          onUpdate: (r: { num: number; den: number }) => {
            ctx.model.ratio_num = r.num
            if (fields.value.has('ratio_den')) ctx.model.ratio_den = r.den
          },
        }),
    },
    ratio_den: { hidden: () => fields.value.has('ratio_num') },
    parent_id: {
      render: (ctx: FormFieldContext) =>
        h(RefSelect, {
          resource: 'users',
          exclude: props.userId ? [props.userId] : [],
          modelValue: (ctx.model.parent_id as string | null) ?? null,
          'onUpdate:modelValue': (v: string | string[] | null) => (ctx.model.parent_id = typeof v === 'string' ? v : null),
        }),
    },
  },
}))

const width = computed(() => (isMobile.value ? '100%' : 'min(980px, 94vw)'))
</script>

<template>
  <AppDialog :show="show" :width="width" fixed-height @update:show="emit('update:show', $event)">
      <template #header>
        <div v-if="u" class="flex min-w-0 flex-col gap-1">
          <div class="flex min-w-0 flex-wrap items-center gap-2">
            <span class="truncate text-[17px] font-semibold">{{ u.username }}</span>
            <StatusTag :value="u.status" field="status" />
          </div>
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] font-normal text-ink-3">
            <span v-if="u.email">{{ u.email }}</span>
            <span v-if="u.parent_id" class="inline-flex items-center gap-1">
              {{ t('usr.subaccountOf') }} <RefLink :id="u.parent_id" resource="users" />
            </span>
          </div>
        </div>
        <span v-else>{{ t('nav.items.users') }}</span>
      </template>

      <AsyncState v-if="!u" :loading="loading" :error="error" :path="`/api/v1/admin/users/${userId ?? ''}`" @retry="loadUser" />
      <template v-else>
        <div v-if="canWrite" class="mb-3 flex flex-wrap gap-2">
          <NButton size="small" secondary @click="pwShow = true">
            <template #icon><KeyRound :size="14" /></template>
            {{ t('usr.actions.resetPassword') }}
          </NButton>
          <NButton size="small" secondary @click="limitShow = true">
            <template #icon><Gauge :size="14" /></template>
            {{ t('nlim.action') }}
          </NButton>
          <NDropdown trigger="click" :options="moreOptions" placement="bottom-start" @select="onMore">
            <NButton size="small" secondary :loading="busy" :aria-label="t('common.more')">
              <template #icon><Ellipsis :size="15" /></template>
            </NButton>
          </NDropdown>
        </div>

        <NAlert v-if="u.status === 'banned' && u.banned_reason" type="error" :show-icon="false" class="mb-3">
          {{ t('usr.bannedReason', { reason: u.banned_reason }) }}
        </NAlert>

        <NTabs :value="activeTab" type="line" :tabs-padding="0" @update:value="(v: string) => emit('update:tab', v)">
          <NTabPane v-for="tb in tabs" :key="tb.name" :name="tb.name" :tab="tb.label" display-directive="if">
            <div class="pt-4">
              <!-- overview -->
              <div v-if="tb.name === 'overview'" class="flex flex-col gap-4">
                <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
                  <StatCard
                    :label="t('usr.stats.activeEnt')"
                    :value="isAdmin && !summary.active ? t('usr.stats.adminAll') : summary.active"
                    :loading="entsLoading && !ents"
                  />
                  <StatCard
                    :label="t('usr.stats.used')"
                    :value="formatBytes(summary.used)"
                    :hint="summary.unlimited ? t('usr.stats.unlimited') : summary.limit ? t('usr.stats.ofLimit', { limit: formatBytes(summary.limit) }) : undefined"
                    :loading="entsLoading && !ents"
                  />
                  <StatCard
                    :label="t('usr.stats.remaining')"
                    :value="
                      summary.unlimited || (isAdmin && !summary.active)
                        ? t('common.unlimited')
                        : formatBytes(Math.max(0, summary.limit - summary.used))
                    "
                    :loading="entsLoading && !ents"
                  />
                  <StatCard :label="t('usr.stats.expires')" :value="expiresText" :loading="entsLoading && !ents" />
                </div>
                <div class="grid grid-cols-1 gap-4 lg:grid-cols-3">
                  <section class="m-panel p-4">
                    <div class="m-eyebrow mb-3">{{ t('usr.profile.account') }}</div>
                    <dl class="m-kv">
                      <dt>{{ t('fields.username') }}</dt>
                      <dd class="font-medium">{{ u.username }}</dd>
                      <dt>{{ t('fields.email') }}</dt>
                      <dd>{{ u.email || '—' }}</dd>
                      <dt>{{ t('fields.telegram_id') }}</dt>
                      <dd>
                        <TelegramBind :user-id="u.id" :telegram-id="u.telegram_id" :can-write="canWrite" @changed="loadUser().then(() => emit('changed'))" />
                      </dd>
                      <dt>{{ t('fields.remark') }}</dt>
                      <dd class="m-prewrap">{{ u.remark || '—' }}</dd>
                    </dl>
                  </section>
                  <section class="m-panel p-4">
                    <div class="m-eyebrow mb-3">{{ t('usr.profile.limits') }}</div>
                    <dl class="m-kv">
                      <template v-for="[k, v] in limitsRows" :key="k">
                        <dt>{{ k }}</dt>
                        <dd class="num">{{ v }}</dd>
                      </template>
                    </dl>
                    <p v-if="nodeLimitCount" class="m-0 mt-3 text-[12.5px]">{{ t('nlim.nodeCount', { n: nodeLimitCount }) }}</p>
                  </section>
                  <section class="m-panel p-4">
                    <div class="m-eyebrow mb-3">{{ t('usr.profile.activity') }}</div>
                    <dl class="m-kv">
                      <dt>{{ t('fields.created_at') }}</dt>
                      <dd><TimeText :value="u.created_at" mode="both" /></dd>
                      <dt>{{ t('fields.last_login_at') }}</dt>
                      <dd><TimeText :value="u.last_login_at" mode="both" /></dd>
                      <dt>{{ t('fields.last_active_at') }}</dt>
                      <dd><TimeText :value="u.last_active_at" mode="both" /></dd>
                    </dl>
                  </section>
                </div>
              </div>

              <!-- plans -->
              <div v-else-if="tb.name === 'plans'">
                <div class="mb-3 flex items-center justify-end">
                  <NButton v-if="canWrite" type="primary" size="small" @click="assignShow = true">
                    <template #icon><Plus :size="15" /></template>
                    {{ t('ent.assign') }}
                  </NButton>
                </div>
                <AsyncState
                  :loading="entsLoading && !ents"
                  :error="entsError"
                  :empty="!entsLoading && !sorted.length"
                  :empty-title="isAdmin ? t('usr.stats.adminAllNodes') : t('ent.empty')"
                  :path="`/api/v1/admin/users/${u.id}/entitlements`"
                  @retry="loadEnts"
                >
                  <div class="grid grid-cols-1 gap-3 xl:grid-cols-2">
                    <EntitlementCard v-for="e in sorted" :key="e.id" :ent="e" :can-write="canWrite" @changed="loadEnts" />
                  </div>
                </AsyncState>
              </div>

              <SubscriptionsTable v-else-if="tb.name === 'subscriptions'" embedded :fixed-query="{ owner_kind: 'user', owner_id: u.id }" />

              <!-- traffic + ledger -->
              <div v-else-if="tb.name === 'traffic'" class="flex flex-col gap-4">
                <div class="m-panel p-4">
                  <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
                    <div class="flex flex-wrap gap-x-5 gap-y-1 text-[12.5px] text-ink-3">
                      <span>{{ t('trf.sum.down') }} <b class="num font-semibold text-ink">{{ formatBytes(seriesSummary.down) }}</b></span>
                      <span>{{ t('trf.sum.up') }} <b class="num font-semibold text-ink">{{ formatBytes(seriesSummary.up) }}</b></span>
                      <span>{{ t('trf.sum.billed') }} <b class="num font-semibold text-ink">{{ formatBytes(seriesSummary.billed) }}</b></span>
                    </div>
                    <RangeSelect v-model="range" :options="[...TRAFFIC_RANGES]" />
                  </div>
                  <AsyncState
                    :loading="series.loading.value && !(series.data.value ?? []).length"
                    :error="series.error.value"
                    :empty="!series.loading.value && !(series.data.value ?? []).length"
                    :empty-title="t('trf.noSeries')"
                    empty-hint=""
                    path="/api/v1/admin/traffic/series"
                    compact
                    @retry="series.run"
                  >
                    <TrafficChart :points="series.data.value ?? []" height="260px" />
                  </AsyncState>
                </div>
                <div>
                  <div class="m-eyebrow mb-2">{{ t('usr.tabs.ledger') }}</div>
                  <div class="m-panel overflow-hidden">
                    <LedgerTable :user-id="u.id" />
                  </div>
                </div>
              </div>

              <UserNodesPanel v-else-if="tb.name === 'nodes'" :user-id="u.id" />

              <!-- settings -->
              <section v-else-if="tb.name === 'settings'" class="m-panel px-5 pt-3">
                <ResourceForm
                  v-if="meta && userRow"
                  :show="true"
                  inline
                  resource="users"
                  :meta="meta"
                  mode="edit"
                  :row="userRow"
                  :overrides="editOverrides"
                  @saved="(row: ResourceRow) => setUser(row as unknown as User)"
                />
              </section>
            </div>
          </NTabPane>
        </NTabs>

        <ResetPasswordDialog v-model:show="pwShow" :user-id="u.id" :username="u.username" />
        <UserLimitDialog v-model:show="limitShow" :user="u" @saved="loadUser().then(() => emit('changed'))" />
        <BanDialog v-model:show="banShow" :user="u" :has-reason-field="fields.has('banned_reason')" @saved="setUser" />
        <AssignPlanDialog v-model:show="assignShow" :user-id="u.id" @assigned="loadEnts" />
      </template>
    </AppDialog>
</template>
