<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import { NTag } from 'naive-ui'
import type { ResourceRow, Server } from '@/api/types'
import { daysUntil, formatBytes } from '@/utils/format'
import { maskAddress, useHideAddresses } from '@/composables/useHideAddresses'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import MeterBar from '@/components/common/MeterBar.vue'

// The server list as a table (batch maintenance / resync); a name opens the
// server drawer like a card does.
const props = defineProps<{ status?: string }>()
const { t } = useI18n()
const route = useRoute()
const hideAddresses = useHideAddresses()
const page = ref<InstanceType<typeof ResourcePage> | null>(null)
const asServer = (row: ResourceRow) => row as unknown as Server
const drawerLink = (id: string) => ({ name: 'servers', query: { ...route.query, server: id } })
const fixedQuery = computed(() => {
  const out: Record<string, string> = {}
  const s = props.status ?? (typeof route.query.status === 'string' ? route.query.status : '')
  if (s && s !== 'all') {
    out.status = s === 'other' ? 'pending' : s === 'offline' ? 'offline,error' : s
  }
  if (typeof route.query.maintenance === 'string' && route.query.maintenance) out.maintenance = route.query.maintenance
  return out
})

function expiryCell(s: Server) {
  if (!s.expire_at) return h('span', { class: 'text-ink-3' }, '—')
  const d = daysUntil(s.expire_at)
  const tone = d === null ? 'text-ink-2' : d < 0 ? 'text-bad' : d <= 7 ? 'text-warn' : 'text-ink-2'
  return h('div', { class: 'flex flex-col gap-0.5 leading-snug' }, [
    h(TimeText, { value: s.expire_at, mode: 'date' }),
    d !== null ? h('span', { class: ['whitespace-nowrap text-[11.5px]', tone] }, d < 0 ? t('srv.expiredAgo', { n: -d }) : t('srv.expireIn', { n: d })) : null,
  ])
}

function quotaCell(s: Server) {
  const used = s.quota_used_bytes ?? 0
  const total = s.monthly_quota_bytes ?? 0
  if (!total) {
    return h('div', { class: 'flex flex-col gap-0.5 leading-snug' }, [
      h('span', { class: 'num' }, formatBytes(used)),
      h('span', { class: 'text-[11.5px] text-ink-3' }, t('srv.noQuota')),
    ])
  }
  return h('div', { class: 'flex min-w-[140px] flex-col gap-1' }, [
    h(MeterBar, { value: (used / total) * 100 }),
    h('span', { class: 'num text-[11.5px] text-ink-3' }, t('srv.quotaOf', { used: formatBytes(used), total: formatBytes(total) })),
  ])
}

const overrides = computed<ResourceOverrides>(() => ({
  canCreate: false,
  canEdit: false,
  columnOrder: [
    'name',
    'status',
    'region',
    'public_ipv4',
    'agent_version',
    'last_heartbeat_at',
    'quota_used_bytes',
    'expire_at',
    'group_id',
  ],
  rowLink: (row) => drawerLink(row.id),
  columns: {
    name: {
      width: 200,
      render: (row) => {
        const s = asServer(row)
        const label = s.name || s.id
        return h('span', { class: 'flex min-w-0 items-center gap-1.5' }, [
          h(RouterLink, { to: drawerLink(s.id), class: 'm-link truncate font-medium', title: label }, () => label),
          s.maintenance ? h(NTag, { size: 'tiny', type: 'warning', bordered: false }, () => t('srv.maintenanceBadge')) : null,
        ])
      },
    },
    status: { width: 110, render: (row) => h(StatusTag, { value: asServer(row).status, field: 'status' }) },
    region: {
      width: 120,
      render: (row) => {
        const s = asServer(row)
        if (!s.region && !s.country_code) return h('span', { class: 'text-ink-3' }, '—')
        return h('span', { class: 'inline-flex items-center gap-1.5' }, [
          s.country_code
            ? h('span', { class: 'mono rounded border border-line px-1 text-[10.5px] uppercase text-ink-2' }, s.country_code)
            : null,
          h('span', { class: 'truncate' }, s.region),
        ])
      },
    },
    public_ipv4: {
      width: 170,
      render: (row) => {
        const s = asServer(row)
        const v4 = s.public_ipv4 ? (hideAddresses.value ? maskAddress(s.public_ipv4) : s.public_ipv4) : ''
        const v6 = s.public_ipv6 ? (hideAddresses.value ? maskAddress(s.public_ipv6) : s.public_ipv6) : ''
        if (!v4 && !v6) return h('span', { class: 'text-ink-3' }, '—')
        return h('div', { class: 'flex flex-col gap-0.5 leading-snug' }, [
          v4 ? h('span', { class: 'mono text-[12.5px]' }, v4) : null,
          v6
            ? h('span', { class: 'mono max-w-[160px] truncate text-[11px] text-ink-3', title: hideAddresses.value ? undefined : v6 }, v6)
            : null,
        ])
      },
    },
    agent_version: {
      width: 110,
      render: (row) => {
        const v = asServer(row).agent_version
        return v ? h('span', { class: 'mono text-[12px]' }, v) : h('span', { class: 'text-ink-3' }, '—')
      },
    },
    last_heartbeat_at: {
      width: 130,
      render: (row) => {
        const s = asServer(row)
        return s.last_heartbeat_at
          ? h(TimeText, { value: s.last_heartbeat_at })
          : h('span', { class: 'text-[12px] text-ink-3' }, t('srv.neverConnected'))
      },
    },
    quota_used_bytes: { title: t('srv.quota'), width: 180, render: (row) => quotaCell(asServer(row)) },
    expire_at: { width: 136, render: (row) => expiryCell(asServer(row)) },
    group_id: { width: 130 },
  },
  batchActions: [
    { key: 'maintenance_on', label: t('srv.maintenanceOn') },
    { key: 'maintenance_off', label: t('srv.maintenanceOff') },
    { key: 'resync', label: t('srv.batchResync') },
  ],
}))

defineExpose({ reload: () => page.value?.reload() })
</script>

<template>
  <ResourcePage ref="page" resource="servers" embedded :fixed-query="fixedQuery" :overrides="overrides" />
</template>
