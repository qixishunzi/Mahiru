<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDataTable, NInput, NSelect, type DataTableColumns } from 'naive-ui'
import { Search } from '@lucide/vue'
import type { LoginLog } from '@/api/types'
import { logApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { enumLabel } from '@/utils/labels'
import { tOr } from '@/i18n'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'

const { t } = useI18n()
const { isMobile } = useBreakpoint()

const page = ref(1)
const pageSize = ref(20)
const q = ref('')
const subjectKind = ref<string | null>(null)
const success = ref<string | null>(null)

const state = useAsync(
  (signal) =>
    logApi.login(
      {
        page: page.value,
        page_size: pageSize.value,
        q: q.value.trim() || undefined,
        subject_kind: subjectKind.value ?? undefined,
        success: success.value ?? undefined,
      },
      signal,
    ),
  { keepData: true },
)

let timer: ReturnType<typeof setTimeout> | null = null
usePolling(() => {
  if (!state.loading.value) void state.run()
}, 30000)

function reload(resetPage = true) {
  if (resetPage) page.value = 1
  void state.run()
}
watch([subjectKind, success], () => reload())
watch(q, () => {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => reload(), 350)
})

const kindOptions = computed(() => ['admin', 'user'].map((v) => ({ label: enumLabel(v), value: v })))
const successOptions = computed(() => [
  { label: t('logs.succeeded'), value: 'true' },
  { label: t('logs.failed'), value: 'false' },
])

const columns = computed<DataTableColumns<LoginLog>>(() => [
  { key: 'at', title: t('logs.time'), width: 150, render: (r) => h(TimeText, { value: r.at, mode: 'both' }) },
  {
    key: 'username',
    title: t('logs.username'),
    minWidth: 150,
    render: (r) =>
      h('div', { class: 'flex min-w-0 flex-col leading-tight' }, [
        r.subject_id
          ? h(RefLink, { resource: r.subject_kind === 'user' ? 'users' : 'admins', id: r.subject_id, label: r.username || undefined })
          : h('span', { class: 'truncate' }, r.username || '—'),
        h('span', { class: 'text-[11px] text-ink-3' }, enumLabel(r.subject_kind)),
      ]),
  },
  {
    key: 'success',
    title: t('logs.success'),
    width: 100,
    render: (r) => h(StatusTag, { value: r.success ? 'ok' : 'failed', label: r.success ? t('logs.succeeded') : t('logs.failed') }),
  },
  {
    key: 'reason',
    title: t('logs.reason'),
    width: 140,
    render: (r) => h('span', { class: 'text-[12.5px]', title: r.reason }, r.reason ? tOr(`logs.loginReasons.${r.reason}`, r.reason) : '—'),
  },
  { key: 'ip', title: t('logs.ip'), width: 140, render: (r) => h('span', { class: 'mono text-[12px]' }, r.ip || '—') },
  {
    key: 'user_agent',
    title: t('logs.userAgent'),
    minWidth: 240,
    render: (r) => h('span', { class: 'block max-w-[420px] truncate text-[12px] text-ink-2', title: r.user_agent }, r.user_agent || '—'),
  },
])

// phones: one stacked column (who and result, then IP · reason · when)
const mobileColumns = computed<DataTableColumns<LoginLog>>(() => [
  {
    key: 'entry',
    title: t('logs.username'),
    render: (r) =>
      h('div', { class: 'flex min-w-0 flex-col gap-1 py-0.5' }, [
        h('div', { class: 'flex min-w-0 items-center gap-2' }, [
          h('span', { class: 'min-w-0 flex-1 truncate text-[13px] font-medium' }, [
            r.username || '—',
            h('span', { class: 'ml-1.5 text-[11.5px] font-normal text-ink-3' }, enumLabel(r.subject_kind)),
          ]),
          h(StatusTag, { value: r.success ? 'ok' : 'failed', label: r.success ? t('logs.succeeded') : t('logs.failed') }),
        ]),
        h('div', { class: 'flex min-w-0 flex-wrap items-center gap-x-2 text-[12px] text-ink-3' }, [
          h('span', { class: 'mono' }, r.ip || '—'),
          r.reason ? h('span', tOr(`logs.loginReasons.${r.reason}`, r.reason)) : null,
          h(TimeText, { value: r.at, class: 'ml-auto' }),
        ]),
      ]),
  },
])

const pagination = computed(() => ({
  page: page.value,
  pageSize: pageSize.value,
  itemCount: state.data.value?.meta.total ?? 0,
  showSizePicker: true,
  pageSizes: [20, 50, 100, 200],
  simple: isMobile.value,
  prefix: ({ itemCount }: { itemCount: number | undefined }) => t('common.total', { n: itemCount ?? 0 }),
}))
function onPage(p: number) {
  page.value = p
  reload(false)
}
function onPageSize(s: number) {
  pageSize.value = s
  reload()
}
const hasFilters = computed(() => !!(q.value || subjectKind.value || success.value))
</script>

<template>
  <div class="m-panel overflow-hidden">
    <div class="grid grid-cols-2 gap-2 border-b border-line px-3 py-2.5 sm:flex sm:flex-wrap sm:items-center">
      <NInput v-model:value="q" size="small" clearable :placeholder="t('logs.search')" class="col-span-2 sm:!w-[220px]">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
      <NSelect
        v-model:value="subjectKind"
        size="small"
        clearable
        :placeholder="t('logs.subjectKind')"
        :options="kindOptions"
        class="min-w-0 sm:!w-[130px]"
      />
      <NSelect
        v-model:value="success"
        size="small"
        clearable
        :placeholder="t('logs.success')"
        :options="successOptions"
        class="min-w-0 sm:!w-[120px]"
      />
    </div>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.data.value ? null : state.error.value"
      :empty="!!state.data.value && !state.data.value.items.length"
      :empty-hint="hasFilters ? '' : undefined"
      path="/api/v1/admin/login-logs"
      @retry="reload(false)"
    >
      <NDataTable
        remote
        size="small"
        :bordered="false"
        :class="{ 'm-no-thead': isMobile }"
        :columns="isMobile ? mobileColumns : columns"
        :data="state.data.value?.items ?? []"
        :loading="state.loading.value"
        :row-key="(r: LoginLog) => r.id"
        :pagination="pagination"
        :scroll-x="isMobile ? undefined : 1000"
        table-layout="fixed"
        @update:page="onPage"
        @update:page-size="onPageSize"
      />
    </AsyncState>
  </div>
</template>
