<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect } from 'naive-ui'
import type { DNSRuleSpec, DNSServerSpec, ResourceRow } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import RefLink from '@/components/common/RefLink.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'
import DnsServersEditor from '@/components/config/DnsServersEditor.vue'
import DnsRulesEditor from '@/components/config/DnsRulesEditor.vue'
import HostsEditor from '@/components/config/HostsEditor.vue'

// `serverId`: the DNS policies of one server, inside its dialog (服务器 → 路由 → DNS)
const props = defineProps<{ serverId?: string }>()
const { t } = useI18n()

const STRATEGIES = ['prefer_ipv4', 'prefer_ipv6', 'ipv4_only', 'ipv6_only']
// Every server runs one embedded Xray, so a policy applies globally or to one server.
const SCOPES = ['global', 'server']
const scopeResource = (scope: unknown) => (scope === 'server' ? 'servers' : scope === 'core_instance' ? 'core-instances' : null)
/** Custom inputs honour the meta's create-only (immutable) flag. */
const locked = (ctx: FormFieldContext) => ctx.mode === 'edit' && !!ctx.field.immutable

const serversOf = (v: unknown): DNSServerSpec[] => (Array.isArray(v) ? (v as DNSServerSpec[]) : [])
const rulesOf = (v: unknown): DNSRuleSpec[] => (Array.isArray(v) ? (v as DNSRuleSpec[]) : [])
const tagsOf = (v: unknown) =>
  serversOf(v)
    .map((s) => s.tag)
    .filter(Boolean)
const hostsOf = (v: unknown) => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, string[]>) : {})

const policyOverrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 640,
  defaults: () => ({ scope: 'global', enabled: true, servers: [{ tag: 'cloudflare', address: 'https://1.1.1.1/dns-query' }], rules: [], hosts: {}, final: 'cloudflare' }),
  columns: {
    scope_id: {
      render: (row: ResourceRow) => {
        const res = scopeResource(row.scope)
        return res ? h(RefLink, { resource: res, id: (row.scope_id as string | null) ?? null }) : h('span', { class: 'text-ink-3' }, '—')
      },
    },
    servers: {
      render: (row: ResourceRow) => {
        const list = serversOf(row.servers)
        return h('div', { class: 'flex flex-col gap-0.5 leading-snug' }, [
          h('div', { class: 'num' }, t('dnsp.serversCount', { n: list.length })),
          list.length ? h('div', { class: 'mono truncate text-[11px] text-ink-3' }, list.map((s) => s.tag).join(', ')) : null,
        ])
      },
    },
    rules: { render: (row: ResourceRow) => h('span', { class: 'num' }, t('dnsp.rulesCount', { n: rulesOf(row.rules).length })) },
    final: { render: (row: ResourceRow) => h('span', { class: 'mono' }, (row.final as string) || '—') },
  },
  form: {
    scope: {
      hidden: () => !!props.serverId,
      render: (ctx) =>
        h(NSelect, {
          value: (ctx.model.scope as string) || 'global',
          options: SCOPES.map((s) => ({ label: enumLabel(s), value: s })),
          disabled: locked(ctx),
          'onUpdate:value': (v: string) => {
            if (ctx.model.scope !== v) ctx.model.scope_id = null
            ctx.model.scope = v
          },
        }),
    },
    scope_id: {
      label: t('dnsp.scopeTarget'),
      hidden: ({ model }) => !!props.serverId || model.scope !== 'server',
      render: (ctx) =>
        h(RefSelect, {
          resource: 'servers',
          modelValue: (ctx.model.scope_id as string | null) ?? null,
          disabled: locked(ctx),
          'onUpdate:modelValue': (v: string | string[] | null) => (ctx.model.scope_id = (v as string | null) ?? null),
        }),
    },
    strategy: { options: STRATEGIES.map((s) => ({ label: enumLabel(s), value: s })) },
    servers: {
      render: ({ model }) =>
        h(DnsServersEditor, { modelValue: serversOf(model.servers), 'onUpdate:modelValue': (v: DNSServerSpec[]) => (model.servers = v) }),
    },
    rules: {
      render: ({ model }) =>
        h(DnsRulesEditor, {
          modelValue: rulesOf(model.rules),
          serverTags: tagsOf(model.servers),
          'onUpdate:modelValue': (v: DNSRuleSpec[]) => (model.rules = v),
        }),
    },
    hosts: {
      render: ({ model }) =>
        h(HostsEditor, { modelValue: hostsOf(model.hosts), 'onUpdate:modelValue': (v: Record<string, string[]>) => (model.hosts = v) }),
    },
    serve_stale: { help: t('dnsp.serveStaleHint') },
    disable_fallback_if_match: { help: t('dnsp.noFallbackIfMatchHint') },
    client_ip: { help: t('dnsp.clientIpHint') },
    final: {
      help: t('dnsp.finalHint'),
      render: ({ model }) =>
        h(NSelect, {
          value: (model.final as string) || null,
          options: tagsOf(model.servers).map((s) => ({ label: s, value: s })),
          clearable: true,
          'onUpdate:value': (v: string | null) => (model.final = v ?? ''),
        }),
    },
  },
}))
</script>

<template>
  <ResourcePage
    resource="dns-policies"
    :title="serverId ? undefined : t('nav.items.dnsPolicies')"
    :embedded="!!serverId"
    :fixed-query="serverId ? { scope: 'server', scope_id: serverId } : undefined"
    :overrides="policyOverrides"
  />
</template>
