<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCheckbox, NInput, NRadioButton, NRadioGroup } from 'naive-ui'
import { Search, Server } from '@lucide/vue'
import { adminApi } from '@/api'
import { usePolling } from '@/composables/useAsync'
import { feedback, reportError } from '@/services/feedback'
import { useAuthStore } from '@/stores/auth'
import PageHeader from '@/components/common/PageHeader.vue'
import AppDialog from '@/components/common/AppDialog.vue'
import TrafficMonitorLive from '@/components/ops/TrafficMonitorLive.vue'
import TrafficMonitorHistory from '@/components/ops/TrafficMonitorHistory.vue'

// 流量监听: who reaches which sites through which node, on servers where
// monitoring is switched on (picked in the 监听的服务器 dialog). 实时 lists the
// open connections; 历史 sums the hourly records. Needs traffic:monitor
// (switching also needs servers:write).
const { t } = useI18n()
const mode = ref<'live' | 'history'>('live')

interface ServerRow {
  id: string
  name: string
  status: string
  traffic_monitor?: boolean
}
const auth = useAuthStore()
const canSwitch = computed(() => auth.can('servers:write'))
const servers = ref<ServerRow[]>([])
const monitoredServers = computed(() => servers.value.filter((s) => s.traffic_monitor))
async function loadServers() {
  try {
    const r = await adminApi.page<ServerRow>('/servers', { page_size: 200, sort: 'name', order: 'asc' })
    servers.value = r.items
  } catch (e) {
    reportError(e)
  }
}
void loadServers()
usePolling(() => void loadServers(), 60_000)

// the dialog edits a copy; 保存 switches only the servers that changed
const picking = ref(false)
const picked = ref<Record<string, boolean>>({})
const saving = ref(false)
// many servers: the list scrolls, and a search narrows it
const pickQuery = ref('')
const pickList = computed(() => {
  const q = pickQuery.value.trim().toLowerCase()
  return q ? servers.value.filter((s) => s.name.toLowerCase().includes(q)) : servers.value
})
function openPicker() {
  pickQuery.value = ''
  picked.value = Object.fromEntries(servers.value.map((s) => [s.id, !!s.traffic_monitor]))
  picking.value = true
}
const changed = computed(() => servers.value.filter((s) => !!picked.value[s.id] !== !!s.traffic_monitor))
async function savePicked() {
  saving.value = true
  try {
    for (const s of changed.value) {
      const on = !!picked.value[s.id]
      await adminApi.patch(`/servers/${s.id}`, { traffic_monitor: on })
      s.traffic_monitor = on
    }
    feedback.success(t('tmon.serversSaved'))
    picking.value = false
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <PageHeader :title="t('nav.items.trafficMonitor')">
      <NButton size="small" @click="openPicker">
        <template #icon><Server :size="15" /></template>
        {{ t('tmon.servers') }}
        <span class="num ml-1.5 text-ink-3">{{ monitoredServers.length }}/{{ servers.length }}</span>
      </NButton>
    </PageHeader>

    <NRadioGroup v-model:value="mode" size="small" class="self-start">
      <NRadioButton value="live">{{ t('tmon.live.tab') }}</NRadioButton>
      <NRadioButton value="history">{{ t('tmon.live.history') }}</NRadioButton>
    </NRadioGroup>

    <TrafficMonitorLive v-if="mode === 'live'" :servers="monitoredServers" />
    <TrafficMonitorHistory v-else />

    <AppDialog v-model:show="picking" :title="t('tmon.servers')" :width="420">
      <NInput v-if="servers.length > 8" v-model:value="pickQuery" clearable :placeholder="t('common.search')" class="mb-2">
        <template #prefix><Search :size="15" class="text-ink-3" /></template>
      </NInput>
      <div class="flex flex-col">
        <NCheckbox
          v-for="s in pickList"
          :key="s.id"
          :checked="!!picked[s.id]"
          :disabled="!canSwitch"
          class="m-pick-row"
          @update:checked="(v: boolean) => (picked = { ...picked, [s.id]: v })"
        >
          <span class="flex min-w-0 items-center gap-2.5">
            <span :class="['h-2 w-2 flex-none rounded-full', s.status === 'online' ? 'bg-ok' : 'bg-ink-3']" />
            <span class="min-w-0 truncate text-[13.5px]">{{ s.name }}</span>
          </span>
        </NCheckbox>
        <span v-if="!servers.length" class="py-6 text-center text-[13px] text-ink-3">—</span>
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <NButton @click="picking = false">{{ t('common.cancel') }}</NButton>
          <NButton type="primary" :loading="saving" :disabled="!canSwitch || !changed.length" @click="savePicked">
            {{ t('common.save') }}
          </NButton>
        </div>
      </template>
    </AppDialog>
  </div>
</template>

<style scoped>
/* the whole row toggles the server */
.m-pick-row {
  display: flex;
  width: 100%;
  min-height: 44px;
  align-items: center;
  padding: 0 4px;
  border-bottom: 1px solid var(--color-line);
}
.m-pick-row:last-of-type {
  border-bottom: 0;
}
.m-pick-row :deep(.n-checkbox__label) {
  min-width: 0;
  flex: 1;
  padding-left: 12px;
}
</style>
