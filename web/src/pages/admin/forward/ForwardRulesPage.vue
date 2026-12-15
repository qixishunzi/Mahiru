<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { NAlert, NSelect } from 'naive-ui'
import type { ForwardACL, ForwardRule, ForwardTarget, HealthCheckSpec, LBParams, ResourceRow } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import { formatBytes, formatLimitRate } from '@/utils/format'
import { resourceLink } from '@/router/links'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import MeterBar from '@/components/common/MeterBar.vue'
import RefLink from '@/components/common/RefLink.vue'
import TargetsEditor from '@/components/network/TargetsEditor.vue'
import AclEditor from '@/components/network/AclEditor.vue'
import HealthCheckEditor from '@/components/network/HealthCheckEditor.vue'
import LbParamsEditor from '@/components/network/LbParamsEditor.vue'
import { hostPort, usagePercent } from '@/components/network/display'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'

// `serverId`: one server's port forwards, inside its dialog (服务器 → 转发)
const props = defineProps<{ serverId?: string }>()
const { t } = useI18n()
const asRule = (r: ResourceRow) => r as unknown as ForwardRule

const engineOf = (c: FormFieldContext) => String(c.model.engine ?? 'userspace')
const nft = (c: FormFieldContext) => engineOf(c) === 'nftables'

function targetLabel(tg: ForwardTarget) {
  if (tg.kind === 'node') return h(RefLink, { resource: 'nodes', id: tg.node_id ?? null })
  if (tg.kind === 'server')
    return h('span', { class: 'inline-flex items-center gap-1' }, [
      h(RefLink, { resource: 'servers', id: tg.server_id ?? null }),
      h('span', { class: 'mono text-[12px] text-ink-3' }, `:${tg.port ?? ''}`),
    ])
  return h('span', { class: 'mono text-[12px]' }, hostPort(tg.address, tg.port) || '—')
}

function targetsCell(r: ForwardRule) {
  const list = r.targets ?? []
  if (!list.length) return h('span', { class: 'text-ink-3' }, '—')
  const main = list.filter((x) => !x.backup)
  const first = main[0] ?? list[0]!
  return h('div', { class: 'flex flex-col gap-0.5' }, [
    h('span', { class: 'inline-flex items-center gap-1.5' }, [
      targetLabel(first),
      list.length > 1 ? h('span', { class: 'text-[11.5px] text-ink-3' }, t('fwd.moreTargets', { n: list.length - 1 })) : null,
    ]),
    list.some((x) => x.backup) ? h('span', { class: 'text-[11.5px] text-ink-3' }, t('fwd.hasBackup')) : null,
  ])
}

const overrides = computed<ResourceOverrides>(() => ({
  columnOrder: props.serverId
    ? ['name', 'protocol', 'listen_port', 'used_bytes', 'enabled']
    : ['name', 'server_id', 'protocol', 'listen_port', 'strategy', 'engine', 'used_bytes', 'enabled', 'managed', 'group_name'],
  drawerWidth: 660,
  defaults: () => ({ protocol: 'tcp', engine: 'userspace', strategy: 'round_robin', port_count: 1, targets: [], enabled: true }),
  columns: {
    protocol: { width: 92, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.protocol ?? 'tcp'))) },
    listen_port: {
      title: t('fwd.listen'),
      width: 150,
      render: (row) => {
        const r = asRule(row)
        const end = r.port_count > 1 ? `-${r.listen_port + r.port_count - 1}` : ''
        return h('span', { class: 'mono' }, `${r.listen_addr || '*'}:${r.listen_port || t('common.auto')}${end}`)
      },
    },
    strategy: { width: 110, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.strategy ?? ''))) },
    engine: { width: 110, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.engine ?? ''))) },
    used_bytes: {
      title: t('fwd.usage'),
      width: 165,
      render: (row) => {
        const r = asRule(row)
        const pct = usagePercent(r.used_bytes, r.quota_bytes)
        if (pct === null) return h('span', { class: 'num text-ink-2' }, formatBytes(r.used_bytes ?? 0))
        return h('div', { class: 'flex flex-col gap-1' }, [
          h('span', { class: 'num text-[12px] text-ink-2' }, `${formatBytes(r.used_bytes)} / ${formatBytes(r.quota_bytes)}`),
          h(MeterBar, { value: pct, showLabel: false }),
        ])
      },
    },
    enabled: { width: 88 },
    managed: { width: 96, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.managed ?? 'manual'))) },
  },
  extraColumns: [
    { key: 'targets_summary', title: t('fwd.targets'), after: 'listen_port', width: 195, render: (row) => targetsCell(asRule(row)) },
    {
      key: 'limits',
      title: t('fwd.limits'),
      after: 'engine',
      width: 120,
      render: (row) => {
        const r = asRule(row)
        const parts = []
        if (r.speed_limit_bps) parts.push(formatLimitRate(r.speed_limit_bps))
        if (r.conn_limit) parts.push(t('fwd.connLimit', { n: r.conn_limit }))
        return h('span', { class: 'num text-[12px] text-ink-2' }, parts.join(' · ') || '—')
      },
    },
  ],
  // chain generated rules are edited through their chain
  rowLink: (row) => (row.managed === 'chain' && row.chain_id ? resourceLink('forward-chains', String(row.chain_id)) : null),
  form: {
    server_id: { help: t('fwd.serverHint'), hidden: () => !!props.serverId },
    listen_port: { help: t('fwd.portAutoHint') },
    port_count: { help: t('fwd.rangeHint') },
    targets: {
      label: t('fwd.targets'),
      render: (c) =>
        h(TargetsEditor, {
          modelValue: (c.model.targets as ForwardTarget[] | null) ?? [],
          'onUpdate:modelValue': (v: ForwardTarget[]) => {
            c.model.targets = v
          },
        }),
    },
    engine: { help: t('fwd.engineHint') },
    strategy: { help: t('fwd.strategyHint') },
    speed_limit_bps: { hidden: nft },
    quota_bytes: { hidden: nft },
    conn_limit: { hidden: nft },
    acl: {
      hidden: nft,
      label: t('fields.acl'),
      render: (c) =>
        h(AclEditor, {
          modelValue: (c.model.acl as ForwardACL | null) ?? null,
          'onUpdate:modelValue': (v: ForwardACL) => {
            c.model.acl = v
          },
        }),
    },
    proxy_protocol: {
      hidden: nft,
      help: t('fwd.proxyProtocolHint'),
      // stored as an integer (0 off, 1 v1, 2 v2)
      render: (c) =>
        h(NSelect, {
          value: Number(c.model.proxy_protocol ?? 0),
          options: [
            { label: t('fwd.ppOff'), value: 0 },
            { label: 'PROXY v1', value: 1 },
            { label: 'PROXY v2', value: 2 },
          ],
          'onUpdate:value': (v: number) => {
            c.model.proxy_protocol = v
          },
        }),
    },
    health_check: {
      hidden: nft,
      label: t('fields.health_check'),
      render: (c) =>
        h(HealthCheckEditor, {
          modelValue: (c.model.health_check as HealthCheckSpec | null) ?? null,
          'onUpdate:modelValue': (v: HealthCheckSpec) => {
            c.model.health_check = v
          },
        }),
    },
    lb_params: {
      label: t('fields.lb_params'),
      render: (c) =>
        h(LbParamsEditor, {
          modelValue: (c.model.lb_params as LBParams | null) ?? null,
          strategy: String(c.model.strategy ?? ''),
          'onUpdate:modelValue': (v: LBParams) => {
            c.model.lb_params = v
          },
        }),
    },
  },
  formExtra: ({ model, row }) =>
    h('div', { class: 'flex flex-col gap-2' }, [
      row?.managed === 'chain' && row.chain_id
        ? h(NAlert, { type: 'warning', showIcon: false, class: 'text-[12.5px]' }, () => [
            t('fwd.chainManagedHint'),
            ' ',
            h(RouterLink, { to: resourceLink('forward-chains', String(row.chain_id)), class: 'm-link' }, () => t('fwd.openChain')),
          ])
        : null,
      String(model.engine ?? '') === 'nftables'
        ? h(NAlert, { type: 'info', showIcon: false, class: 'text-[12.5px]' }, () => t('fwd.nftablesHint'))
        : null,
    ]),
  transform: (payload) => {
    if ('proxy_protocol' in payload) payload.proxy_protocol = Number(payload.proxy_protocol ?? 0)
    return payload
  },
}))
</script>

<template>
  <ResourcePage
    resource="forward-rules"
    :title="serverId ? undefined : t('nav.items.forwardRules')"
    :embedded="!!serverId"
    :fixed-query="serverId ? { server_id: serverId } : undefined"
    :overrides="overrides"
  />
</template>
