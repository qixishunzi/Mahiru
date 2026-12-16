<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NSwitch, NTabPane, NTabs, NTag } from 'naive-ui'
import { RefreshCw, Trash2 } from '@lucide/vue'
import type { AgentTask, ResourceMeta, ResourceRow, Server, ServerMetric } from '@/api/types'
import type { LiveMetrics, ServerMetricsEvent, ServerStatusEvent } from '@/api/ops'
import { resourceApi } from '@/api/resources'
import { useMetaStore } from '@/stores/meta'
import { useAuthStore } from '@/stores/auth'
import { useEventStream } from '@/composables/useEventStream'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { confirmResourceDelete } from '@/composables/useResourceDelete'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import ResourceForm from '@/components/resource/ResourceForm.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import TaskTable from '@/components/ops/TaskTable.vue'
import TaskDetailDrawer from '@/components/ops/TaskDetailDrawer.vue'
import { asLiveMetrics, liveToMetric } from '@/components/ops/metrics'
import ServerOverview from './ServerOverview.vue'
import ServerMetricsPanel from './ServerMetricsPanel.vue'
import InterfacesTable from './InterfacesTable.vue'
import ServerLogsPanel from './ServerLogsPanel.vue'
import ServerNodesPanel from './ServerNodesPanel.vue'
import ServerAgentPanel from './ServerAgentPanel.vue'
import ServerRoutingPanel from './ServerRoutingPanel.vue'
import ForwardRulesPage from '@/pages/admin/forward/ForwardRulesPage.vue'
import { resyncServer, setServerMaintenance } from './actions'
import AppDialog from '@/components/common/AppDialog.vue'

// Everything about one server in a drawer over the card grid: live overview
// and charts, its nodes and forwards, the agent, logs / tasks and settings.
type ServerDrawerTab = 'overview' | 'nodes' | 'forwards' | 'routing' | 'agent' | 'logs' | 'settings'

const props = defineProps<{ show: boolean; serverId: string | null; tab: string }>()
const emit = defineEmits<{ 'update:show': [boolean]; 'update:tab': [string]; changed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const metaStore = useMetaStore()
const { isMobile } = useBreakpoint()

const server = shallowRef<Server | null>(null)
const loading = ref(false)
const error = shallowRef<unknown>(null)
const live = shallowRef<LiveMetrics | null>(null)
const liveAt = ref<string | null>(null)
const liveSamples = ref<ServerMetric[]>([])
const meta = shallowRef<ResourceMeta | null>(null)

async function load() {
  if (!props.serverId) return
  loading.value = true
  error.value = null
  try {
    server.value = await resourceApi.get<Server>('servers', props.serverId)
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.show, props.serverId] as const,
  ([show, id], prev) => {
    if (!show || !id) return
    if (prev && prev[1] === id && server.value?.id === id) return
    server.value = null
    live.value = null
    liveAt.value = null
    liveSamples.value = []
    void load()
    if (!meta.value)
      void metaStore
        .get('servers')
        .then((m) => (meta.value = m))
        .catch(() => null)
  },
  { immediate: true },
)

useEventStream(['server.metrics', 'server.status'], (ev) => {
  if (!props.show || !props.serverId) return
  if (ev.topic === 'server.metrics') {
    const d = ev.data as unknown as ServerMetricsEvent
    if (d?.server_id !== props.serverId || !d.metrics) return
    live.value = d.metrics
    liveAt.value = ev.at
    liveSamples.value = [...liveSamples.value, liveToMetric(props.serverId, ev.at, d.metrics)].slice(-240)
  } else {
    const d = ev.data as unknown as ServerStatusEvent
    if (d?.server_id !== props.serverId || !server.value) return
    server.value = { ...server.value, status: d.status }
  }
})

const metrics = computed<LiveMetrics | null>(() => live.value ?? asLiveMetrics(server.value?.last_metrics))
const serverRow = computed(() => server.value as unknown as ResourceRow | null)
const canWrite = computed(() => auth.can('servers:write'))
// settings only edit; read-only facts (status, versions, hardware…) are on the overview tab
const settingsOverrides = computed(() => {
  const form: Record<string, { hidden: boolean }> = { maintenance: { hidden: true }, traffic_monitor: { hidden: true } }
  for (const f of meta.value?.fields ?? []) if (f.read_only) form[f.name] = { hidden: true }
  return { form }
})

const tabs = computed(() => {
  const out: { name: ServerDrawerTab; label: string }[] = [{ name: 'overview', label: t('srv.drawer.tabOverview') }]
  if (auth.can('nodes:read')) out.push({ name: 'nodes', label: t('srv.drawer.tabNodes') })
  if (auth.can('forwards:read')) out.push({ name: 'forwards', label: t('srv.drawer.tabForwards') })
  if (auth.can('routing:read')) out.push({ name: 'routing', label: t('srv.drawer.tabRouting') })
  out.push({ name: 'agent', label: t('srv.drawer.tabAgent') })
  if (auth.can('logs:read') || auth.can('tasks:read')) out.push({ name: 'logs', label: t('srv.drawer.tabLogs') })
  if (canWrite.value) out.push({ name: 'settings', label: t('srv.drawer.tabSettings') })
  return out
})
const activeTab = computed(() => (tabs.value.some((x) => x.name === props.tab) ? props.tab : 'overview'))

// --- actions -----------------------------------------------------------------
const toggling = ref(false)
const resyncing = ref(false)
const taskShow = ref(false)
const taskOpen = shallowRef<AgentTask | null>(null)

async function toggleMaintenance(on: boolean) {
  if (!server.value) return
  toggling.value = true
  const saved = await setServerMaintenance(server.value, on)
  toggling.value = false
  if (saved) {
    server.value = { ...server.value, ...saved }
    emit('changed')
  }
}

async function resync() {
  if (!server.value) return
  resyncing.value = true
  if (await resyncServer(server.value)) {
    void load()
    emit('changed')
  }
  resyncing.value = false
}

function onAgentChanged() {
  void load()
  emit('changed')
}

async function remove() {
  const s = server.value
  if (!s) return
  if (await confirmResourceDelete('servers', s.id, s.name)) {
    emit('changed')
    emit('update:show', false)
  }
}

function onSaved(row: ResourceRow) {
  server.value = row as unknown as Server
  emit('changed')
}

function onTask(task: AgentTask) {
  taskOpen.value = task
  taskShow.value = true
}

const width = computed(() => (isMobile.value ? '100%' : 'min(1040px, 92vw)'))
</script>

<template>
  <AppDialog :show="show" :width="width" fixed-height @update:show="emit('update:show', $event)">
    <template #header>
      <div v-if="server" class="flex min-w-0 flex-col gap-1">
        <div class="flex min-w-0 flex-wrap items-center gap-2">
          <span class="truncate text-[17px] font-semibold">{{ server.name || server.id }}</span>
          <StatusTag :value="server.status" field="status" />
          <NTag v-if="server.maintenance" size="small" type="warning" :bordered="false">{{ t('srv.maintenanceBadge') }}</NTag>
        </div>
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] font-normal text-ink-3">
          <span v-if="server.country_code || server.region">
            <span v-if="server.country_code" class="mono mr-1 rounded border border-line px-1 text-[10.5px] uppercase text-ink-2">{{
              server.country_code
            }}</span>
            {{ server.region }}
          </span>
          <span v-if="server.public_ipv4" class="mono">{{ server.public_ipv4 }}</span>
        </div>
      </div>
      <span v-else>{{ t('nav.items.servers') }}</span>
    </template>

    <AsyncState v-if="!server" :loading="loading" :error="error" :path="`/api/v1/admin/servers/${serverId ?? ''}`" @retry="load" />
    <NTabs v-else :value="activeTab" type="line" :tabs-padding="0" @update:value="(v: string) => emit('update:tab', v)">
      <NTabPane v-for="tb in tabs" :key="tb.name" :name="tb.name" :tab="tb.label" display-directive="if">
        <div class="pt-4">
          <div v-if="tb.name === 'overview'" class="flex flex-col gap-4">
            <ServerOverview :server="server" :live="metrics" :live-at="liveAt" />
            <ServerMetricsPanel :server-id="server.id" :live-samples="liveSamples" />
            <InterfacesTable :server-id="server.id" />
            <section class="m-panel p-5">
              <h3 class="m-0 mb-3 text-[14px] font-semibold">{{ t('srv.addresses') }}</h3>
              <ResourcePage resource="server-addresses" embedded :fixed-query="{ server_id: server.id }" />
            </section>
          </div>
          <ServerNodesPanel v-else-if="tb.name === 'nodes'" :server-id="server.id" />
          <ForwardRulesPage v-else-if="tb.name === 'forwards'" :server-id="server.id" />
          <ServerRoutingPanel v-else-if="tb.name === 'routing'" :server="server" />
          <ServerAgentPanel v-else-if="tb.name === 'agent'" :server="server" @changed="onAgentChanged" @task="onTask" />
          <div v-else-if="tb.name === 'logs'" class="flex flex-col gap-4">
            <ServerLogsPanel v-if="auth.can('logs:read')" :server-id="server.id" />
            <TaskTable v-if="auth.can('tasks:read')" :server-id="server.id" embedded />
          </div>
          <div v-else-if="tb.name === 'settings'" class="flex flex-col gap-4">
            <section class="m-panel flex flex-wrap items-center justify-between gap-3 p-4">
              <label class="flex items-center gap-2 text-[13px]">
                <NSwitch :value="server.maintenance" :loading="toggling" @update:value="toggleMaintenance" />
                <span>
                  <span class="font-medium">{{ t('srv.maintenanceBadge') }}</span>
                </span>
              </label>
              <NButton size="small" secondary :loading="resyncing" @click="resync">
                <template #icon><RefreshCw :size="14" /></template>
                {{ t('srv.resync') }}
              </NButton>
            </section>
            <section class="m-panel px-5 pt-3">
              <ResourceForm
                v-if="meta && serverRow"
                :show="true"
                inline
                resource="servers"
                :meta="meta"
                mode="edit"
                :row="serverRow"
                :overrides="settingsOverrides"
                @saved="onSaved"
              />
            </section>
            <section class="m-panel flex flex-wrap items-center justify-between gap-3 border-bad p-4">
              <div>
                <div class="text-[13px] font-medium text-bad">{{ t('srv.deleteServer') }}</div>
              </div>
              <NButton size="small" type="error" secondary @click="remove">
                <template #icon><Trash2 :size="14" /></template>
                {{ t('common.delete') }}
              </NButton>
            </section>
          </div>
        </div>
      </NTabPane>
    </NTabs>

    <TaskDetailDrawer v-model:show="taskShow" :task-id="taskOpen?.id ?? null" :initial="taskOpen" />
  </AppDialog>
</template>
