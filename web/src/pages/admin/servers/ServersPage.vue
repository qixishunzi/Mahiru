<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NInput } from 'naive-ui'
import { ArrowUpCircle, Eye, EyeOff, Plus, Search } from '@lucide/vue'
import { useAuthStore } from '@/stores/auth'
import { usePolling } from '@/composables/useAsync'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import ViewTabs from '@/components/ops/ViewTabs.vue'
import ServerCard from '@/components/servers/ServerCard.vue'
import { useServerFleet } from '@/components/servers/useServerFleet'
import ViewToggle from '@/components/common/ViewToggle.vue'
import { useViewMode } from '@/composables/useViewMode'
import { useHideAddresses } from '@/composables/useHideAddresses'
import { countByStatus, filterCards, type StatusFilter } from '@/components/servers/serverCard'

const ResourcePage = defineAsyncComponent(() => import('@/components/resource/ResourcePage.vue'))
const ServerDrawer = defineAsyncComponent(() => import('@/components/servers/ServerDrawer.vue'))
const AddServerDialog = defineAsyncComponent(() => import('@/components/servers/AddServerDialog.vue'))
const ServerTable = defineAsyncComponent(() => import('@/components/servers/ServerTable.vue'))
const AgentUpgradeDialog = defineAsyncComponent(() => import('@/components/servers/AgentUpgradeDialog.vue'))

// Servers as live cards (former monitoring page); a card opens the server
// drawer. `?server=<id>` (and `&stab=<tab>`) deep-link to a drawer.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

// servers (live cards, or the same servers as a table with batch actions;
// the choice is remembered) and server groups. `?tab=list` is the old URL
// of the table.
const mode = useViewMode('servers', 'card')
const hideAddresses = useHideAddresses()
if (route.query.tab === 'list') {
  mode.value = 'list'
  void router.replace({ query: {} })
}
const view = computed(() => (route.query.tab === 'groups' ? 'groups' : 'servers'))
const views = computed(() => [
  { name: 'servers', label: t('srv.tabServers') },
  { name: 'groups', label: t('srv.tabGroups') },
])
const table = ref<{ reload: () => void } | null>(null)
function setView(v: string) {
  void router.replace({ query: v === 'servers' ? {} : { tab: v } })
}

const fleet = useServerFleet()
onMounted(() => void fleet.load())
// quotas and expiry are not streamed; refresh them now and then
usePolling(() => void fleet.load(), 60000)

const q = ref('')
const status = ref<StatusFilter>('all')
const exactStatus = computed(() => {
  const s = typeof route.query.status === 'string' ? route.query.status : ''
  return s === 'error' || s === 'pending' ? s : ''
})
const maintenanceOnly = computed(() => route.query.maintenance === 'true')

watch(
  () => route.query.status,
  (s) => {
    if (s === 'online' || s === 'offline' || s === 'other') status.value = s
    else if (s === 'error') status.value = 'offline'
    else if (s === 'pending') status.value = 'other'
    else if (!s) status.value = 'all'
  },
  { immediate: true },
)

function pickStatus(next: StatusFilter) {
  status.value = next
  setQuery({ status: next === 'all' ? null : next, maintenance: null })
}

const counts = computed(() => countByStatus(fleet.cards.value))
const shown = computed(() => {
  let list = filterCards(fleet.cards.value, q.value, status.value)
  if (exactStatus.value) list = list.filter((c) => c.status === exactStatus.value)
  if (maintenanceOnly.value) list = list.filter((c) => c.maintenance)
  return list
})

// agents older than the version the panel ships (the red dot on the button and on those cards)
const outdated = computed(() => fleet.cards.value.filter((c) => c.agent_upgrade))
const upgradeShow = ref(false)
const upgradePick = ref<string[] | null>(null)
function openUpgrade(ids: string[] | null) {
  upgradePick.value = ids
  upgradeShow.value = true
}
const filters = computed(() =>
  (['all', 'online', 'offline', 'other'] as const).map((k) => ({ key: k, label: t(`srv.filter.${k}`, { n: counts.value[k] }) })),
)

// --- drawer (URL-synced) -------------------------------------------------------
const openId = computed(() => (typeof route.query.server === 'string' ? route.query.server : null))
const drawerTab = computed(() => (typeof route.query.stab === 'string' ? route.query.stab : 'overview'))
function setQuery(patch: Record<string, string | null>) {
  const query = { ...route.query }
  for (const [k, v] of Object.entries(patch)) {
    if (v === null) delete query[k]
    else query[k] = v
  }
  void router.replace({ query })
}
function openServer(id: string, tab?: string) {
  setQuery({ server: id, stab: tab ?? null })
}
function onDrawerShow(v: boolean) {
  if (!v) setQuery({ server: null, stab: null })
}
function onDrawerTab(v: string) {
  setQuery({ stab: v === 'overview' ? null : v })
}

const addShow = ref(false)
const drawerMounted = ref(false)
const upgradeMounted = ref(false)
const addMounted = ref(false)
watch(openId, (v) => {
  if (v) drawerMounted.value = true
}, { immediate: true })
watch(upgradeShow, (v) => {
  if (v) upgradeMounted.value = true
})
watch(addShow, (v) => {
  if (v) addMounted.value = true
})
function onChanged() {
  void fleet.load()
  void table.value?.reload()
}
</script>

<template>
  <div class="flex flex-col">
    <PageHeader :title="t('nav.sections.servers')" class="!mb-2.5">
      <NButton v-if="auth.can('updates:write')" secondary @click="openUpgrade(null)">
        <template #icon><ArrowUpCircle :size="16" /></template>
        {{ t('srv.upgradeAgent') }}
        <span
          v-if="outdated.length"
          class="ml-1.5 inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-bad px-1 text-[11px] text-white"
          >{{ outdated.length }}</span
        >
      </NButton>
      <NButton v-if="auth.can('servers:write')" type="primary" @click="addShow = true">
        <template #icon><Plus :size="16" /></template>
        {{ t('srv.addServer') }}
      </NButton>
    </PageHeader>

    <div class="mb-5 flex items-end justify-between gap-3">
      <ViewTabs :model-value="view" :tabs="views" class="!mb-0 min-w-0 flex-1" @update:model-value="setView" />
      <div v-if="view === 'servers'" class="flex shrink-0 items-center gap-1.5">
        <NButton
          size="small"
          quaternary
          :aria-pressed="hideAddresses"
          :title="hideAddresses ? t('srv.showAddresses') : t('srv.hideAddresses')"
          @click="hideAddresses = !hideAddresses"
        >
          <template #icon><EyeOff v-if="hideAddresses" :size="15" /><Eye v-else :size="15" /></template>
          {{ hideAddresses ? t('srv.showAddresses') : t('srv.hideAddresses') }}
        </NButton>
        <ViewToggle v-model="mode" />
      </div>
    </div>

    <template v-if="view === 'servers' && mode === 'card'">
      <div class="mb-4 flex flex-wrap items-center gap-2">
        <NInput v-model:value="q" size="small" clearable :placeholder="t('srv.search')" style="width: 240px; max-width: 100%">
          <template #prefix><Search :size="14" class="text-ink-3" /></template>
        </NInput>
        <div class="inline-flex flex-wrap rounded-md border border-line p-0.5" role="group" :aria-label="t('fields.status')">
          <button
            v-for="f in filters"
            :key="f.key"
            type="button"
            class="h-7 rounded px-2.5 text-[12.5px]"
            :class="status === f.key ? 'bg-brand-soft font-medium text-ink' : 'text-ink-2 hover:text-ink'"
            :aria-pressed="status === f.key"
            @click="pickStatus(f.key)"
          >
            {{ f.label }}
          </button>
        </div>
      </div>

      <AsyncState
        :loading="fleet.loading.value && !fleet.loaded.value"
        :error="fleet.loaded.value ? null : fleet.error.value"
        :empty="fleet.loaded.value && !shown.length"
        :empty-title="fleet.cards.value.length ? t('state.noMatches') : t('srv.emptyTitle')"
        :empty-hint="fleet.cards.value.length ? '' : t('srv.emptyHint')"
        path="/api/v1/admin/servers"
        @retry="fleet.load"
      >
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <ServerCard
            v-for="c in shown"
            :key="c.id"
            :card="c"
            :node-count="fleet.nodeCounts.value[c.id] ?? null"
            :can-upgrade="auth.can('updates:write')"
            @open="(tab?: string) => openServer(c.id, tab)"
            @upgrade="openUpgrade([c.id])"
          />
        </div>
      </AsyncState>
    </template>

    <ServerTable v-else-if="view === 'servers'" ref="table" />
    <ResourcePage v-else resource="server-groups" embedded />

    <ServerDrawer
      v-if="drawerMounted"
      :show="!!openId"
      :server-id="openId"
      :tab="drawerTab"
      @update:show="onDrawerShow"
      @update:tab="onDrawerTab"
      @changed="onChanged"
    />
    <AgentUpgradeDialog
      v-if="upgradeMounted"
      v-model:show="upgradeShow"
      :cards="fleet.cards.value"
      :preselect="upgradePick"
      @finished="fleet.load"
    />
    <AddServerDialog v-if="addMounted" v-model:show="addShow" @created="onChanged" />
  </div>
</template>
