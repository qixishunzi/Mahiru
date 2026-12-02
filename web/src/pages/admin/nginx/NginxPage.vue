<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { Play } from '@lucide/vue'
import type { ForwardACL, ResourceRow } from '@/api/types'
import { configApi, summarizeResult } from '@/api/config'
import { feedback } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import StatusTag from '@/components/common/StatusTag.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import AclEditor from '@/components/config/AclEditor.vue'

const { t } = useI18n()

const KINDS = ['static', 'http_proxy', 'ws_proxy', 'grpc_proxy', 'stream_tcp', 'stream_udp']
const isStream = (k: unknown) => k === 'stream_tcp' || k === 'stream_udp'

const overrides = computed<ResourceOverrides>(() => ({
  defaults: () => ({ kind: 'http_proxy', listen_port: 443, tls: true, enabled: true, server_names: [], upstreams: [] }),
  columns: {
    listen_port: { render: (row: ResourceRow) => h('span', { class: 'num mono' }, String(row.listen_port ?? '—')) },
    version: { render: (row: ResourceRow) => h('span', { class: 'num' }, `v${Number(row.version) || 0}`) },
    status: {
      render: (row: ResourceRow) =>
        row.status
          ? h('span', { title: (row.error as string) || undefined }, [h(StatusTag, { value: String(row.status) })])
          : h('span', { class: 'text-ink-3' }, '—'),
    },
  },
  form: {
    kind: { options: KINDS.map((k) => ({ label: enumLabel(k), value: k })) },
    server_names: { hidden: ({ model }) => isStream(model.kind) },
    tls: { hidden: ({ model }) => model.kind === 'stream_udp' },
    certificate_id: { hidden: ({ model }) => !model.tls || model.kind === 'stream_udp' },
    path: { hidden: ({ model }) => isStream(model.kind) },
    root: { hidden: ({ model }) => model.kind !== 'static' },
    upstreams: { hidden: ({ model }) => model.kind === 'static', help: t('ngx.upstreamsHint') },
    acl: {
      render: ({ model }) =>
        h(AclEditor, {
          modelValue: (model.acl as ForwardACL | null) ?? {},
          'onUpdate:modelValue': (v: ForwardACL) => (model.acl = v),
        }),
    },
  },
  rowActions: [
    {
      key: 'apply',
      label: t('ngx.apply'),
      icon: Play,
      perm: 'nginx:write',
      handler: async (row: ResourceRow, ctx) => {
        const r = await configApi.applyNginx(row.id)
        const s = summarizeResult(r)
        feedback.success(s ? `${t('ngx.applied')} · ${s}` : t('ngx.applied'))
        await ctx.reload()
      },
    },
  ],
}))
</script>

<template>
  <ResourcePage resource="nginx-services" :title="t('ngx.title')" :overrides="overrides" />
</template>
