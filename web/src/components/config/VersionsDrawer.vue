<script setup lang="ts">
import { computed, h, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, type DataTableColumns } from 'naive-ui'
import type { ResourceVersion } from '@/api/types'
import { useAsync } from '@/composables/useAsync'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { formatBytes, formatNumber, shortId } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import TimeText from '@/components/common/TimeText.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import AppDialog from '@/components/common/AppDialog.vue'

// Version history of a versioned resource (resource_versions) with restore.

const props = defineProps<{
  show: boolean
  title: string
  /** API path shown when the endpoint is missing. */
  path: string
  currentVersion?: number
  canRestore: boolean
  load: (signal: AbortSignal) => Promise<ResourceVersion[]>
  restore: (version: number) => Promise<unknown>
}>()
const emit = defineEmits<{ 'update:show': [boolean]; restored: [number] }>()
const { t } = useI18n()
const { isMobile } = useBreakpoint()

const state = useAsync((s) => props.load(s), { immediate: false })
watch(
  () => props.show,
  (s) => {
    if (s) void state.run()
  },
  { immediate: true },
)

async function doRestore(v: ResourceVersion) {
  const ok = await confirmDialog({ content: t('rset.restoreConfirm', { v: v.version }) })
  if (!ok) return
  try {
    await props.restore(v.version)
    feedback.success(t('rset.restored', { v: v.version }))
    emit('restored', v.version)
    void state.run()
  } catch (e) {
    reportError(e)
  }
}

function detail(v: ResourceVersion): string {
  const d = v.data ?? {}
  const parts: string[] = []
  if (typeof d.entries === 'number') parts.push(t('rset.entriesN', { n: formatNumber(d.entries) }))
  if (typeof d.size === 'number') parts.push(formatBytes(d.size))
  if (typeof d.sha256 === 'string' && d.sha256) parts.push(`sha256 ${shortId(d.sha256, 6)}`)
  return parts.join(' · ')
}

const columns = computed<DataTableColumns<ResourceVersion>>(() => [
  {
    key: 'version',
    title: t('fields.version'),
    width: 110,
    render: (v) =>
      h('span', { class: 'inline-flex items-center gap-2' }, [
        h('span', { class: 'num font-medium' }, `v${v.version}`),
        v.version === props.currentVersion ? h(StatusTag, { value: 'active', label: t('rset.current') }) : null,
      ]),
  },
  { key: 'created_at', title: t('fields.created_at'), width: 130, render: (v) => h(TimeText, { value: v.created_at }) },
  {
    key: 'note',
    title: t('rset.note'),
    minWidth: 160,
    render: (v) =>
      h('div', { class: 'flex flex-col' }, [
        h('span', { class: 'text-[13px]' }, v.note || '—'),
        detail(v) ? h('span', { class: 'mono text-[11px] text-ink-3' }, detail(v)) : null,
      ]),
  },
  {
    key: 'actions',
    title: '',
    width: 90,
    render: (v) =>
      props.canRestore && v.version !== props.currentVersion
        ? h(NButton, { size: 'tiny', secondary: true, onClick: () => doRestore(v) }, () => t('rset.restore'))
        : null,
  },
])

const rows = computed(() => [...(state.data.value ?? [])].sort((a, b) => b.version - a.version))
</script>

<template>
  <AppDialog :show="show" :width="isMobile ? '100%' : 640" :title="title" @update:show="emit('update:show', $event)">
      <AsyncState
        :loading="state.loading.value"
        :error="state.error.value"
        :empty="!state.loading.value && !rows.length"
        :empty-title="t('rset.noVersions')"
        empty-hint=""
        :path="path"
        compact
        @retry="state.run"
      >
        <NDataTable size="small" :bordered="false" :columns="columns" :data="rows" :row-key="(v: ResourceVersion) => v.id" />
      </AsyncState>
    </AppDialog>
</template>
