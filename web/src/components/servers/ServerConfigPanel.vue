<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, type DataTableColumns } from 'naive-ui'
import { RefreshCw } from '@lucide/vue'
import type { ConfigRevision } from '@/api/types'
import { serverApi } from '@/api/ops'
import { useAsync } from '@/composables/useAsync'
import { useEventStream } from '@/composables/useEventStream'
import { useAuthStore } from '@/stores/auth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import CopyText from '@/components/common/CopyText.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import { resyncServer } from './actions'
import { stackColumns } from '@/utils/stackColumns'
import { useBreakpoint } from '@/composables/useBreakpoint'

const props = defineProps<{ serverId: string; serverName: string }>()
const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n()
const { isMobile } = useBreakpoint()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('servers:write'))

const state = useAsync((signal) => serverApi.state(props.serverId, signal), { keepData: true })
const revisions = useAsync((signal) => serverApi.revisions(props.serverId, signal), { keepData: true })
const resyncing = ref(false)
const rollingBack = ref<number | null>(null)

function reload() {
  void state.reload()
  void revisions.reload()
}

useEventStream(['deploy'], (ev) => {
  const d = ev.data as { server_id?: string }
  if (d?.server_id === props.serverId) reload()
})

async function resync() {
  resyncing.value = true
  const ok = await resyncServer({ id: props.serverId, name: props.serverName })
  resyncing.value = false
  if (ok) {
    reload()
    emit('changed')
  }
}

async function rollback(rev: ConfigRevision) {
  const ok = await confirmDialog({ content: t('srv.rollbackConfirm', { name: props.serverName, rev: rev.revision }) })
  if (!ok) return
  rollingBack.value = rev.revision
  try {
    await serverApi.rollback(props.serverId, rev.revision)
    feedback.success(t('srv.rolledBack'))
    reload()
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    rollingBack.value = null
  }
}

const shortDigest = (d: string) => (d ? (d.length > 18 ? `${d.slice(0, 18)}…` : d) : '—')

const columns = computed<DataTableColumns<ConfigRevision>>(() => [
  { key: 'revision', title: t('srv.revision'), width: 90, render: (r) => h('span', { class: 'num font-medium' }, `#${r.revision}`) },
  { key: 'status', title: t('fields.status'), width: 120, render: (r) => h(StatusTag, { value: r.status }) },
  { key: 'stage', title: t('srv.stage'), width: 120, render: (r) => r.stage || '—' },
  {
    key: 'reason',
    title: t('srv.reason'),
    minWidth: 180,
    render: (r) => h('span', { class: 'block max-w-[280px] truncate', title: r.reason }, r.reason || '—'),
  },
  {
    key: 'digest',
    title: t('srv.digest'),
    width: 180,
    render: (r) => h('span', { class: 'mono text-[12px] text-ink-2', title: r.digest }, shortDigest(r.digest)),
  },
  { key: 'created_at', title: t('fields.created_at'), width: 130, render: (r) => h(TimeText, { value: r.created_at }) },
  { key: 'applied_at', title: t('srv.appliedAt'), width: 130, render: (r) => h(TimeText, { value: r.applied_at }) },
  {
    key: 'error',
    title: t('fields.error'),
    minWidth: 160,
    render: (r) =>
      r.error
        ? h('span', { class: 'block max-w-[260px] truncate text-bad', title: r.error }, r.error)
        : h('span', { class: 'text-ink-3' }, '—'),
  },
  {
    key: 'actions',
    title: '',
    width: 90,
    render: (r) =>
      canWrite.value && r.revision !== state.data.value?.desired_revision
        ? h(NButton, { size: 'tiny', secondary: true, loading: rollingBack.value === r.revision, onClick: () => rollback(r) }, () =>
            t('srv.rollback'),
          )
        : null,
  },
])
</script>

<template>
  <div class="flex flex-col gap-4">
    <section class="m-panel p-5">
      <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
        <h3 class="m-0 text-[14px] font-semibold">{{ t('srv.tabConfig') }}</h3>
        <div class="flex items-center gap-2">
          <NButton v-if="canWrite" size="small" secondary :loading="resyncing" @click="resync">
            <template #icon><RefreshCw :size="14" /></template>
            {{ t('srv.resync') }}
          </NButton>
        </div>
      </div>
      <AsyncState
        :loading="state.loading.value && !state.data.value"
        :error="state.error.value"
        :path="`/api/v1/admin/servers/${serverId}/state`"
        compact
        @retry="state.run"
      >
        <template v-if="state.data.value">
          <div class="mb-4 flex flex-wrap items-center gap-2">
            <StatusTag
              :value="state.data.value.in_sync ? 'synced' : 'pending'"
              :label="state.data.value.in_sync ? t('srv.inSync') : t('srv.outOfSync')"
            />
            <StatusTag
              :value="state.data.value.online ? 'online' : 'offline'"
              :label="state.data.value.online ? t('srv.agentOnline') : t('srv.agentOffline')"
            />
            <span v-if="state.data.value.connected_via" class="text-[12px] text-ink-3">
              {{ t('srv.via') }} {{ enumLabel(state.data.value.connected_via) }}
            </span>
            <span v-if="state.data.value.last_heartbeat_at" class="text-[12px] text-ink-3">
              · {{ t('srv.heartbeat') }} <TimeText :value="state.data.value.last_heartbeat_at" />
            </span>
          </div>
          <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div class="rounded-md border border-line bg-surface-2 p-4">
              <div class="m-eyebrow mb-1">{{ t('srv.desired') }}</div>
              <div class="num text-[22px] font-semibold">#{{ state.data.value.desired_revision }}</div>
              <div class="mt-1 text-[12px] text-ink-3">
                <CopyText
                  v-if="state.data.value.desired_digest"
                  :text="state.data.value.desired_digest"
                  :display="shortDigest(state.data.value.desired_digest)"
                />
                <span v-else>—</span>
              </div>
            </div>
            <div class="rounded-md border p-4" :class="state.data.value.in_sync ? 'border-line bg-surface-2' : 'border-warn bg-warn-soft'">
              <div class="m-eyebrow mb-1">{{ t('srv.applied') }}</div>
              <div class="num text-[22px] font-semibold">#{{ state.data.value.applied_revision }}</div>
              <div class="mt-1 text-[12px] text-ink-3">
                <CopyText
                  v-if="state.data.value.applied_digest"
                  :text="state.data.value.applied_digest"
                  :display="shortDigest(state.data.value.applied_digest)"
                />
                <span v-else>—</span>
              </div>
            </div>
          </div>
          <div class="mt-4">
            <div class="m-eyebrow mb-2">{{ t('srv.lastApplyError') }}</div>
            <CodeBlock v-if="state.data.value.last_apply_error" :code="state.data.value.last_apply_error" wrap max-height="200px" />
            <div v-else class="text-[13px] text-ink-3">{{ t('srv.noApplyError') }}</div>
          </div>
        </template>
      </AsyncState>
    </section>

    <section class="m-panel overflow-hidden">
      <div class="px-5 pb-3 pt-5">
        <h3 class="m-0 text-[14px] font-semibold">{{ t('srv.revisions') }}</h3>
      </div>
      <AsyncState
        :loading="revisions.loading.value && !revisions.data.value"
        :error="revisions.error.value"
        :empty="!!revisions.data.value && !revisions.data.value.length"
        :path="`/api/v1/admin/servers/${serverId}/revisions`"
        compact
        @retry="revisions.run"
      >
        <NDataTable
          size="small"
          :bordered="false"
          :class="{ 'm-no-thead': isMobile }"
          :columns="isMobile ? stackColumns(columns) : columns"
          :data="revisions.data.value ?? []"
          :row-key="(r: ConfigRevision) => r.id"
          :scroll-x="isMobile ? undefined : 1100"
          table-layout="fixed"
          :max-height="480"
        />
      </AsyncState>
    </section>
  </div>
</template>
