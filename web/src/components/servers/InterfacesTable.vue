<script setup lang="ts">
import { computed, h, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDataTable, NTag, type DataTableColumns } from 'naive-ui'
import type { ServerInterface } from '@/api/types'
import { serverApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import { formatBytes, formatRate } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import { stackColumns } from '@/utils/stackColumns'
import { useBreakpoint } from '@/composables/useBreakpoint'

const props = defineProps<{ serverId: string }>()
const { t } = useI18n()
const { isMobile } = useBreakpoint()

const state = useAsync((signal) => serverApi.interfaces(props.serverId, signal), { keepData: true })
usePolling(() => void state.reload(), 30000)
watch(
  () => props.serverId,
  () => void state.run(),
)

const columns = computed<DataTableColumns<ServerInterface>>(() => [
  { key: 'name', title: t('ipr.name'), width: 120, render: (r) => h('span', { class: 'mono font-medium' }, r.name) },
  {
    key: 'up',
    title: t('ipr.up'),
    width: 90,
    render: (r) => h(StatusTag, { value: r.up ? 'active' : 'disabled', label: r.up ? t('ipr.linkUp') : t('ipr.linkDown') }),
  },
  {
    key: 'addresses',
    title: t('ipr.addresses'),
    minWidth: 220,
    render: (r) => {
      const list = r.addresses ?? []
      if (!list.length) return h('span', { class: 'text-ink-3' }, '—')
      return h(
        'div',
        { class: 'flex flex-wrap gap-1' },
        list.map((a) => h(NTag, { size: 'small', bordered: false }, () => h('span', { class: 'mono' }, a))),
      )
    },
  },
  { key: 'mac', title: t('ipr.mac'), width: 160, render: (r) => h('span', { class: 'mono text-[12px] text-ink-2' }, r.mac || '—') },
  { key: 'mtu', title: t('ipr.mtu'), width: 80, render: (r) => h('span', { class: 'num' }, r.mtu ? String(r.mtu) : '—') },
  { key: 'rx_rate', title: t('ipr.rxRate'), width: 120, render: (r) => h('span', { class: 'num' }, formatRate(r.rx_rate)) },
  { key: 'tx_rate', title: t('ipr.txRate'), width: 120, render: (r) => h('span', { class: 'num' }, formatRate(r.tx_rate)) },
  { key: 'rx_bytes', title: t('ipr.rx'), width: 120, render: (r) => h('span', { class: 'num text-ink-2' }, formatBytes(r.rx_bytes)) },
  { key: 'tx_bytes', title: t('ipr.tx'), width: 120, render: (r) => h('span', { class: 'num text-ink-2' }, formatBytes(r.tx_bytes)) },
])
</script>

<template>
  <section class="m-panel overflow-hidden">
    <div class="px-5 pb-3 pt-4">
      <h3 class="m-0 text-[14px] font-semibold">{{ t('srv.interfaces') }}</h3>
    </div>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :empty="!!state.data.value && !state.data.value.length"
      :empty-title="t('srv.noInterfaces')"
      empty-hint=""
      :path="`/api/v1/admin/servers/${serverId}/interfaces`"
      compact
      @retry="state.run"
    >
      <NDataTable
        size="small"
        :bordered="false"
        :class="{ 'm-no-thead': isMobile }"
        :columns="isMobile ? stackColumns(columns) : columns"
        :data="state.data.value ?? []"
        :row-key="(r: ServerInterface) => r.id || r.name"
        :scroll-x="isMobile ? undefined : 1100"
        table-layout="fixed"
      />
    </AsyncState>
  </section>
</template>
