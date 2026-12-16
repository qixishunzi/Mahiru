<script setup lang="ts">
import { computed, h, ref, shallowRef, type VNodeChild } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect } from 'naive-ui'
import { FileInput, Gauge, KeyRound, PlaneLanding } from '@lucide/vue'
import { resourceApi } from '@/api/resources'
import type { AgentTask, Outbound, ProxySpec, ResourceRow } from '@/api/types'
import { networkApi } from '@/api/network'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import { formatLatency } from '@/utils/format'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import RefLink from '@/components/common/RefLink.vue'
import ProxySpecEditor from '@/components/network/ProxySpecEditor.vue'
import OutboundTestDialog from '@/components/network/OutboundTestDialog.vue'
import LandingDialog from '@/components/network/LandingDialog.vue'
import ImportTextDialog from '@/components/network/ImportTextDialog.vue'
import { proxySummary } from '@/components/network/proxySpec'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'

// `serverId`: the outbounds of one server, inside its dialog (服务器 → 路由 → 出站);
// `groups`: only its outbound groups, i.e. Xray balancers (路由 → 负载均衡)
const props = defineProps<{ serverId?: string; groups?: boolean }>()
const { t } = useI18n()
const pageRef = ref<InstanceType<typeof ResourcePage> | null>(null)
const asOutbound = (r: ResourceRow) => r as unknown as Outbound

const KINDS = ['direct', 'block', 'dns', 'proxy', 'landing', 'node', 'external', 'wireguard', 'group', 'custom']
const DIALS = ['proxy', 'wireguard', 'node', 'external', 'landing']
const NO_SOCKET = ['block', 'dns', 'group', 'custom']

const kindOf = (c: FormFieldContext) => String(c.model.kind ?? '')
const only =
  (...kinds: string[]) =>
  (c: FormFieldContext) =>
    !kinds.includes(kindOf(c))

// --- dialogs ------------------------------------------------------------------
const testShow = ref(false)
const testRow = shallowRef<Outbound | null>(null)
const landingShow = ref(false)
const importShow = ref(false)
const imported = shallowRef<Outbound[] | null>(null)

function onTestFinished(_tk: AgentTask) {
  void pageRef.value?.reload()
}

async function rotateLink(row: Outbound) {
  const ok = await confirmDialog({ content: t('outb.rotateConfirm', { name: row.name }) })
  if (!ok) return
  try {
    await networkApi.rotateLink(row.id)
    feedback.success(t('outb.rotated'))
  } catch (e) {
    reportError(e)
  }
}

// 全部测试: every testable outbound of this server, tested from it
const TESTABLE = (o: Outbound) => !['block', 'dns', 'group'].includes(o.kind) && o.enabled
async function testAll() {
  if (!props.serverId) return
  try {
    const list = (await resourceApi.all<Outbound>('outbounds', { server_id: props.serverId })).filter(TESTABLE)
    if (!list.length) {
      feedback.info(t('outb.testAllNone'))
      return
    }
    await Promise.all(list.map((o) => networkApi.testOutbound(o.id, { server_id: props.serverId })))
    feedback.success(t('outb.testAllStarted', { n: list.length }))
    // results land in each row's health / latency as the agent answers
    for (const ms of [5000, 15000]) setTimeout(() => void pageRef.value?.reload(), ms)
  } catch (e) {
    reportError(e)
  }
}

async function runImport(text: string) {
  const list = (await networkApi.importOutbounds(text)) ?? []
  imported.value = list
  feedback.success(t('outb.imported', { n: list.length }))
  void pageRef.value?.reload()
  return list
}

function target(o: Outbound): VNodeChild {
  const via = o.via_outbound_id
    ? h('span', { class: 'text-[11.5px] text-ink-3' }, [t('outb.via'), ' ', h(RefLink, { resource: 'outbounds', id: o.via_outbound_id })])
    : null
  let main: VNodeChild
  switch (o.kind) {
    case 'proxy':
    case 'wireguard':
      main = h('span', { class: 'mono text-[12px]' }, proxySummary(o.proxy as ProxySpec) || '—')
      break
    case 'landing':
      main = h('span', { class: 'inline-flex flex-wrap items-center gap-1' }, [
        h(RefLink, { resource: 'servers', id: o.landing_server_id }),
        h('span', { class: 'text-ink-3' }, '·'),
        h(RefLink, { resource: 'inbounds', id: o.landing_inbound_id }),
      ])
      break
    case 'node':
      main = h(RefLink, { resource: 'nodes', id: o.node_id })
      break
    case 'external':
      main = h(RefLink, { resource: 'external-nodes', id: o.external_node_id })
      break
    case 'group':
      main = h('span', null, [
        t('outb.members', { n: o.members?.length ?? 0 }),
        o.strategy ? h('span', { class: 'ml-1 text-ink-3' }, `· ${enumLabel(o.strategy)}`) : null,
      ])
      break
    case 'direct':
      main = h('span', { class: 'mono text-[12px] text-ink-2' }, o.source_ip || o.interface || '—')
      break
    default:
      main = h('span', { class: 'text-ink-3' }, '—')
  }
  return h('div', { class: 'flex flex-col gap-0.5' }, [main, via])
}

const overrides = computed<ResourceOverrides>(() => ({
  columnOrder: props.groups
    ? ['name', 'enabled']
    : props.serverId
    ? ['name', 'kind', 'health', 'latency_ms', 'egress_ip', 'enabled']
    : ['name', 'kind', 'server_id', 'health', 'latency_ms', 'egress_ip', 'enabled'],
  drawerWidth: 640,
  defaults: () => (props.groups ? { kind: 'group', strategy: 'least_ping', enabled: true } : { kind: 'direct', enabled: true }),
  columns: {
    kind: { width: 110, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.kind ?? ''))) },
    server_id: {
      title: t('outb.scope'),
      render: (row) =>
        row.server_id
          ? h(RefLink, { resource: 'servers', id: String(row.server_id) })
          : h('span', { class: 'text-ink-3' }, t('outb.global')),
    },
    health: { width: 110, render: (row) => h(StatusTag, { value: String(row.health || 'unknown') }) },
    latency_ms: {
      width: 100,
      render: (row) => h('span', { class: 'num' }, row.checked_at ? formatLatency(Number(row.latency_ms ?? 0)) : '—'),
    },
    egress_ip: { render: (row) => h('span', { class: 'mono text-[12px]' }, String(row.egress_ip || '—')) },
  },
  extraColumns: [{ key: 'target', title: t('outb.target'), after: props.groups ? 'name' : 'kind', render: (row) => target(asOutbound(row)) }],
  form: {
    kind: {
      hidden: () => !!props.groups,
      render: (c) =>
        h(NSelect, {
          value: kindOf(c) || null,
          disabled: c.mode === 'edit' && kindOf(c) === 'landing',
          options: KINDS.filter((k) => k !== 'landing' || (c.mode === 'edit' && kindOf(c) === 'landing')).map((k) => ({
            label: enumLabel(k),
            value: k,
          })),
          'onUpdate:value': (v: string) => {
            c.model.kind = v
          },
        }),
      help: t('outb.kindHint'),
    },
    proxy: {
      hidden: only('proxy', 'wireguard'),
      label: t('outb.proxyParams'),
      render: (c) =>
        h(ProxySpecEditor, {
          modelValue: (c.model.proxy as ProxySpec | null) ?? null,
          wireguard: kindOf(c) === 'wireguard',
          'onUpdate:modelValue': (v: ProxySpec) => {
            c.model.proxy = v
          },
        }),
    },
    members: { hidden: only('group'), help: t('outb.membersHint') },
    strategy: { hidden: only('group') },
    fallback_id: { hidden: only('group'), help: t('outb.fallbackHint') },
    // read-only probe and landing details mean nothing for these kinds
    landing_server_id: { hidden: only('landing') },
    landing_inbound_id: { hidden: only('landing') },
    health: { hidden: (c) => ['block', 'dns', 'group'].includes(kindOf(c)) },
    egress_ip: { hidden: (c) => ['block', 'dns', 'group'].includes(kindOf(c)) },
    latency_ms: { hidden: (c) => ['block', 'dns', 'group'].includes(kindOf(c)) },
    checked_at: { hidden: (c) => ['block', 'dns', 'group'].includes(kindOf(c)) },
    node_id: { hidden: (c) => !['node', 'landing'].includes(kindOf(c)) },
    external_node_id: { hidden: only('external') },
    custom: { hidden: only('custom'), help: t('outb.customHint') },
    via_outbound_id: { hidden: only(...DIALS), help: t('outb.viaHint') },
    source_ip: { hidden: (c) => NO_SOCKET.includes(kindOf(c)), help: t('outb.sourceIpHint') },
    interface: { hidden: (c) => NO_SOCKET.includes(kindOf(c)) },
    domain_strategy: { hidden: (c) => NO_SOCKET.includes(kindOf(c)) },
    server_id: { help: t('outb.serverHint'), hidden: () => !!props.serverId },
  },
  transform: (payload, mode) => {
    const kind = String(payload.kind ?? '')
    const proxy = payload.proxy as ProxySpec | null | undefined
    if (proxy && kind === 'wireguard') payload.proxy = { ...proxy, protocol: 'wireguard' }
    if (mode === 'create' && !['proxy', 'wireguard', 'landing'].includes(kind)) delete payload.proxy
    return payload
  },
  rowActions: [
    {
      key: 'test',
      label: t('outb.test'),
      icon: Gauge,
      perm: 'outbounds:write',
      show: (row) => !['block', 'dns', 'group'].includes(String(row.kind)),
      handler: (row) => {
        testRow.value = asOutbound(row)
        testShow.value = true
      },
    },
    {
      key: 'rotate',
      label: t('outb.rotateLink'),
      icon: KeyRound,
      perm: 'outbounds:write',
      show: (row) => row.kind === 'landing' && !!row.link_credential_id,
      handler: (row) => rotateLink(asOutbound(row)),
    },
  ],
  toolbarActions: props.groups
    ? []
    : [
        ...(props.serverId
          ? [{ key: 'test-all', label: t('outb.testAll'), icon: Gauge, perm: 'outbounds:write', handler: () => void testAll() }]
          : []),
    {
      key: 'landing',
      label: t('outb.landing'),
      icon: PlaneLanding,
      perm: 'outbounds:write',
      handler: () => {
        landingShow.value = true
      },
    },
    {
      key: 'import',
      label: t('outb.import'),
      icon: FileInput,
      perm: 'outbounds:write',
      handler: () => {
        imported.value = null
        importShow.value = true
      },
    },
  ],
}))
const IMPORT_LINKS_HINT = ['vless://…', 'ss://…', 'trojan://…'].join('\n')
</script>

<template>
  <div>
    <ResourcePage
      ref="pageRef"
      resource="outbounds"
      :title="serverId ? undefined : t('nav.items.outbounds')"
      :embedded="!!serverId"
      :fixed-query="serverId ? { server_id: serverId, ...(groups ? { kind: 'group' } : {}) } : undefined"
      :overrides="overrides"
    />
    <OutboundTestDialog v-model:show="testShow" :outbound="testRow" @finished="onTestFinished" />
    <LandingDialog v-model:show="landingShow" :server-id="serverId" @created="() => pageRef?.reload()" />
    <ImportTextDialog
      v-model:show="importShow"
      :title="t('outb.importTitle')"
      :hint="t('outb.importHint')"
      :placeholder="IMPORT_LINKS_HINT"
      :submit="runImport"
    >
      <template #result>
        <div v-if="imported" class="rounded-md border border-line bg-surface-2 px-3 py-2">
          <div class="mb-1 text-[12.5px] text-ink-2">{{ t('outb.imported', { n: imported.length }) }}</div>
          <ul class="m-0 flex list-none flex-col gap-0.5 p-0 text-[12.5px]">
            <li v-for="o in imported" :key="o.id"><RefLink :id="o.id" resource="outbounds" :label="o.name" /></li>
          </ul>
        </div>
      </template>
    </ImportTextDialog>
  </div>
</template>
