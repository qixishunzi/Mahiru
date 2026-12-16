<script setup lang="ts">
import { computed, defineAsyncComponent, h, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NTag } from 'naive-ui'
import { CalendarPlus, Download, Gauge, KeyRound, PanelRightOpen, Plus, Upload } from '@lucide/vue'
import AccountAvatar, { adminEntityAvatarUrl } from '@/components/common/AccountAvatar.vue'
import type { ResourceRow, User, UserStats } from '@/api/types'
import { usersApi } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'
import { downloadResponse } from '@/utils/browser'
import { daysUntil, formatBytes } from '@/utils/format'
import { usePolling } from '@/composables/useAsync'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import TimeText from '@/components/common/TimeText.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import UserCard from '@/components/users/UserCard.vue'
import OnlinePopover from '@/components/users/OnlinePopover.vue'
import UserSummary from '@/components/users/UserSummary.vue'
import { expiryText } from '@/components/users/userDisplay'
import { userFormOverrides } from '@/components/users/userForm'

const ResetPasswordDialog = defineAsyncComponent(() => import('@/components/users/ResetPasswordDialog.vue'))
const CreateUserDialog = defineAsyncComponent(() => import('@/components/users/CreateUserDialog.vue'))
const ImportUsersDialog = defineAsyncComponent(() => import('@/components/users/ImportUsersDialog.vue'))
const PlanPickDialog = defineAsyncComponent(() => import('@/components/users/PlanPickDialog.vue'))
const RenewDialog = defineAsyncComponent(() => import('@/components/users/RenewDialog.vue'))
const UserLimitDialog = defineAsyncComponent(() => import('@/components/users/UserLimitDialog.vue'))
const UserDrawer = defineAsyncComponent(() => import('@/components/users/UserDrawer.vue'))

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

// `?user=<id>` (and `&utab=<tab>`) opens a user's drawer, so a user can be linked to.
const drawerId = computed(() => (typeof route.query.user === 'string' ? route.query.user : null))
const drawerTab = computed(() => (typeof route.query.utab === 'string' ? route.query.utab : 'overview'))
function setQuery(patch: Record<string, string | null>) {
  const query = { ...route.query }
  for (const [k, v] of Object.entries(patch)) {
    if (v === null) delete query[k]
    else query[k] = v
  }
  void router.replace({ query })
}
const openUser = (id: string) => setQuery({ user: id, utab: null })

const page = ref<InstanceType<typeof ResourcePage> | null>(null)
const asUser = (r: ResourceRow) => r as unknown as User

// --- summary row and state chips (?state=) ----------------------------------------
const state = computed(() => (typeof route.query.state === 'string' ? route.query.state : ''))
const listQuery = computed(() => {
  const q: Record<string, string> = {}
  if (state.value) q.state = state.value
  return q
})
const stats = ref<UserStats | null>(null)
async function loadStats() {
  try {
    stats.value = await usersApi.stats()
  } catch {
    // the summary is extra: the list works without it
  }
}
void loadStats()
// online users, their connections, IPs and speed: kept fresh
usePolling(() => loadStats(), 10000)
const onlineOf = (id: string) => stats.value?.online_users?.[id] ?? null
function reload() {
  void page.value?.reload()
  void loadStats()
}

function quotaText(u: User): string {
  if (!(u.plans ?? []).length) return '—'
  const lim = u.traffic_limit ?? 0
  return `${formatBytes(u.traffic_used ?? 0)} / ${lim < 0 ? t('usr.card.unlimited') : formatBytes(lim)}`
}

// --- dialogs -------------------------------------------------------------------
const createShow = ref(false)
const importShow = ref(false)
// 限速 dialog (general + per-node limits)
const limitUser = ref<User | null>(null)
const renewShow = ref(false)
const pwUser = ref<User | null>(null)

const createMounted = ref(false)
const importMounted = ref(false)
const limitMounted = ref(false)
const renewMounted = ref(false)
const planPickMounted = ref(false)
const drawerMounted = ref(false)
watch(createShow, (v) => { if (v) createMounted.value = true })
watch(importShow, (v) => { if (v) importMounted.value = true })
watch(limitUser, (v) => { if (v) limitMounted.value = true })
watch(renewShow, (v) => { if (v) renewMounted.value = true })
watch(drawerId, (v) => { if (v) drawerMounted.value = true }, { immediate: true })

async function onCreated(u: User) {
  await page.value?.reload()
  void loadStats()
  openUser(u.id)
}

async function exportCsv() {
  try {
    await downloadResponse(await usersApi.exportCsv(), 'mahiru-users.csv')
    feedback.success(t('trf.exported'))
  } catch (e) {
    reportError(e)
  }
}

// "assign_plan" batch action: the payload comes from a plan picker.
const planPick = ref<{ count: number; resolve: (v: { plan_id: string } | undefined) => void } | null>(null)
function pickPlan(count: number): Promise<{ plan_id: string } | undefined> {
  planPickMounted.value = true
  return new Promise((resolve) => {
    planPick.value = { count, resolve }
  })
}
function closePlanPick(v: { plan_id: string } | undefined) {
  planPick.value?.resolve(v)
  planPick.value = null
}

const overrides = computed<ResourceOverrides>(() => ({
  // per-node limits are edited in the 限速 dialog; share ratio and from-plan placeholders with UserDrawer
  form: userFormOverrides(t),
  columnOrder: ['email', 'remark', 'status'],
  // cards by default; the admin can switch to the table (remembered)
  defaultView: 'card',
  card: (r) => h(UserCard, { user: asUser(r), online: onlineOf(r.id), onOpen: () => openUser(r.id) }),
  rowLink: (r) => ({ name: 'users', query: { ...route.query, user: r.id } }),
  columns: {
    username: {
      width: 190,
      render: (r) => {
        const u = asUser(r)
        return h('span', { class: 'flex min-w-0 items-center gap-2' }, [
          h(AccountAvatar, { username: u.username, src: adminEntityAvatarUrl('user', u.id, u.avatar_version), size: 24 }),
          h(
            'a',
            {
              href: '#',
              class: 'm-link truncate font-medium',
              title: u.username,
              onClick: (e: MouseEvent) => {
                e.preventDefault()
                openUser(u.id)
              },
            },
            u.username,
          ),
          u.admin_id ? h(NTag, { size: 'tiny', bordered: false, type: 'warning' }, () => t('tmon.adminTag')) : null,
        ])
      },
    },
    email: { width: 190 },
    remark: { width: 160 },
    status: { width: 100 },
  },
  toolbarActions: [
    { key: 'renew', label: t('usr.renew.action'), icon: CalendarPlus, perm: 'users:write', handler: () => (renewShow.value = true) },
    { key: 'export', label: t('common.export'), icon: Download, perm: 'users:read', handler: () => exportCsv() },
    { key: 'import', label: t('common.import'), icon: Upload, perm: 'users:write', handler: () => (importShow.value = true) },
    { key: 'create', label: t('usr.addUser'), icon: Plus, perm: 'users:write', primary: true, handler: () => (createShow.value = true) },
  ],
  batchActions: [
    {
      key: 'assign_plan',
      label: t('usr.batch.assignPlan'),
      payload: (rows) => pickPlan(rows.length),
    },
  ],
  extraColumns: [
    {
      key: 'plans',
      title: t('usr.columns.plans'),
      width: 150,
      render: (r) => {
        const text = (asUser(r).plans ?? []).join(' · ')
        return h('span', { class: 'block truncate text-ink-2', title: text || undefined }, text || '—')
      },
    },
    {
      key: 'quota',
      title: t('usr.columns.quota'),
      width: 170,
      render: (r) => h('span', { class: 'num whitespace-nowrap text-ink-2' }, quotaText(asUser(r))),
    },
    {
      key: 'month',
      title: t('usr.columns.month'),
      width: 195,
      render: (r) =>
        h('span', { class: 'num whitespace-nowrap text-ink-2' }, `↑ ${formatBytes(asUser(r).month_up ?? 0)} · ↓ ${formatBytes(asUser(r).month_down ?? 0)}`),
    },
    {
      key: 'online',
      title: t('usr.columns.online'),
      width: 100,
      render: (r) => {
        const o = onlineOf(r.id)
        return o ? h(OnlinePopover, { online: o }) : h('span', { class: 'text-ink-3' }, '—')
      },
    },
    {
      key: 'expires',
      title: t('usr.columns.expires'),
      width: 120,
      render: (r) => {
        const u = asUser(r)
        if (!(u.plans ?? []).length) return h('span', { class: 'text-ink-3' }, '—')
        const e = expiryText(daysUntil(u.plan_expires_at), t)
        return h('span', { class: ['whitespace-nowrap', e.tone] }, e.text)
      },
    },
    {
      key: 'last_active_at',
      title: t('usr.columns.lastActive'),
      width: 135,
      render: (r) => h(TimeText, { value: asUser(r).last_active_at }),
    },
  ],
  rowActions: [
    {
      key: 'detail',
      label: t('usr.actions.openDetail'),
      icon: PanelRightOpen,
      handler: (row) => openUser(row.id),
    },
    {
      key: 'limits',
      label: t('nlim.action'),
      icon: Gauge,
      perm: 'users:write',
      handler: (row) => {
        limitUser.value = asUser(row)
      },
    },
    {
      key: 'password',
      label: t('usr.actions.resetPassword'),
      icon: KeyRound,
      perm: 'users:write',
      handler: (row) => {
        pwUser.value = asUser(row)
      },
    },
  ],
}))
</script>

<template>
  <div>
    <ResourcePage ref="page" resource="users" :title="t('nav.items.users')" :fixed-query="listQuery" :overrides="overrides">
      <template #above-table>
        <UserSummary :stats="stats" :state="state" @update:state="(v: string) => setQuery({ state: v || null })" />
      </template>
    </ResourcePage>
    <CreateUserDialog v-if="createMounted" v-model:show="createShow" @created="onCreated" />
    <ImportUsersDialog v-if="importMounted" v-model:show="importShow" @imported="reload" />
    <UserLimitDialog v-if="limitMounted" :show="!!limitUser" :user="limitUser" @update:show="(v: boolean) => !v && (limitUser = null)" @saved="reload" />
    <RenewDialog v-if="renewMounted" v-model:show="renewShow" @renewed="reload" />
    <PlanPickDialog
      v-if="planPickMounted"
      :show="!!planPick"
      :count="planPick?.count ?? 0"
      @update:show="(v: boolean) => !v && closePlanPick(undefined)"
      @pick="(id: string) => closePlanPick({ plan_id: id })"
    />
    <UserDrawer
      v-if="drawerMounted"
      :show="!!drawerId"
      :user-id="drawerId"
      :tab="drawerTab"
      @update:show="(v: boolean) => !v && setQuery({ user: null, utab: null })"
      @update:tab="(v: string) => setQuery({ utab: v === 'overview' ? null : v })"
      @changed="reload"
    />
    <ResetPasswordDialog
      v-if="pwUser"
      :show="!!pwUser"
      :user-id="pwUser.id"
      :username="pwUser.username"
      @update:show="(v: boolean) => (pwUser = v ? pwUser : null)"
    />
  </div>
</template>
