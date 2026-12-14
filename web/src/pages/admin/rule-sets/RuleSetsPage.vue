<script setup lang="ts">
import { computed, h, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect } from 'naive-ui'
import { Copy, History, RefreshCw } from '@lucide/vue'
import type { ResourceRow, RuleSet } from '@/api/types'
import { configApi } from '@/api/config'
import { useAuthStore } from '@/stores/auth'
import { feedback } from '@/services/feedback'
import { copyText } from '@/utils/browser'
import { enumLabel } from '@/utils/labels'
import { formatBytes, formatNumber } from '@/utils/format'
import StatusTag from '@/components/common/StatusTag.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import VersionsDrawer from '@/components/config/VersionsDrawer.vue'

const { t } = useI18n()
const auth = useAuthStore()

const KINDS = ['domain', 'ip', 'mixed', 'geoip', 'geosite', 'asn']
const SOURCES = ['inline', 'remote']
const INLINE_FORMATS = ['text', 'yaml']
const REMOTE_FORMATS = ['text', 'yaml', 'srs', 'mrs']
const opts = (list: string[]) => list.map((v) => ({ label: enumLabel(v), value: v }))

const page = ref<InstanceType<typeof ResourcePage> | null>(null)
const versionsShow = ref(false)
const versionsOf = shallowRef<RuleSet | null>(null)

const overrides = computed<ResourceOverrides>(() => ({
  defaults: () => ({ kind: 'domain', source: 'inline', format: 'text', interval_hours: 24, enabled: true }),
  columns: {
    entries: { render: (row: ResourceRow) => h('span', { class: 'num' }, formatNumber(Number(row.entries) || 0)) },
    size: { render: (row: ResourceRow) => h('span', { class: 'num' }, formatBytes(Number(row.size) || 0)) },
    version: { render: (row: ResourceRow) => h('span', { class: 'num' }, `v${Number(row.version) || 0}`) },
    last_status: {
      render: (row: ResourceRow) =>
        row.last_status
          ? h('span', { title: (row.last_error as string) || undefined }, [h(StatusTag, { value: String(row.last_status) })])
          : h('span', { class: 'text-ink-3' }, '—'),
    },
    sha256: {
      render: (row: ResourceRow) =>
        h('span', { class: 'mono text-[11.5px] text-ink-2', title: String(row.sha256 ?? '') }, row.sha256 ? `${String(row.sha256).slice(0, 12)}…` : '—'),
    },
  },
  form: {
    kind: { options: opts(KINDS) },
    source: {
      half: true,
      render: ({ model, mode, field }) =>
        h(NSelect, {
          value: String(model.source || 'inline'),
          options: opts(SOURCES),
          disabled: mode === 'edit' && !!field.immutable,
          'onUpdate:value': (v: string) => {
            model.source = v
            if (v === 'inline' && !INLINE_FORMATS.includes(String(model.format ?? ''))) {
              model.format = 'text'
            }
          },
        }),
    },
    format: {
      half: true,
      render: ({ model, mode, field }) =>
        h(NSelect, {
          value: String(model.format || 'text'),
          options: opts(model.source === 'inline' ? INLINE_FORMATS : REMOTE_FORMATS),
          disabled: mode === 'edit' && !!field.immutable,
          'onUpdate:value': (v: string) => (model.format = v),
        }),
    },
    url: { hidden: ({ model }) => model.source !== 'remote', help: t('rset.urlHint') },
    interval_hours: { hidden: ({ model }) => model.source !== 'remote' },
    expected_sha256: { hidden: ({ model }) => model.source !== 'remote', help: t('rset.sha256Hint') },
    content: {
      hidden: ({ model }) => model.source !== 'inline',
      help: t('rset.contentHint'),
      render: ({ model }) =>
        h(NInput, {
          type: 'textarea',
          class: 'mono',
          rows: 10,
          value: String(model.content ?? ''),
          inputProps: { spellcheck: false },
          'onUpdate:value': (v: string) => (model.content = v),
        }),
    },
    client_url: { help: t('rset.clientUrlHint') },
  },
  rowActions: [
    {
      key: 'update',
      label: t('rset.updateNow'),
      icon: RefreshCw,
      perm: 'rule_sets:write',
      show: (row: ResourceRow) => row.source === 'remote',
      handler: async (row: ResourceRow, ctx) => {
        await configApi.updateRuleSet(row.id)
        feedback.success(t('rset.updated'))
        await ctx.reload()
      },
    },
    {
      key: 'versions',
      label: t('rset.versions'),
      icon: History,
      handler: (row: ResourceRow) => {
        versionsOf.value = row as unknown as RuleSet
        versionsShow.value = true
      },
    },
    {
      key: 'client-url',
      label: t('rset.copyClientUrl'),
      icon: Copy,
      show: (row: ResourceRow) => !!row.client_url,
      handler: async (row: ResourceRow) => {
        if (await copyText(String(row.client_url))) feedback.success(t('common.copied'))
      },
    },
  ],
}))
</script>

<template>
  <div>
    <ResourcePage ref="page" resource="rule-sets" :title="t('rset.title')" :overrides="overrides" />
    <VersionsDrawer
      v-if="versionsOf"
      v-model:show="versionsShow"
      :title="t('rset.versionsTitle', { name: versionsOf.name })"
      :path="`/api/v1/admin/rule-sets/${versionsOf.id}/versions`"
      :current-version="versionsOf.version"
      :can-restore="auth.can('rule_sets:write')"
      :load="(s: AbortSignal) => configApi.ruleSetVersions(versionsOf!.id, s)"
      :restore="(v: number) => configApi.restoreRuleSetVersion(versionsOf!.id, v)"
      @restored="page?.reload()"
    />
  </div>
</template>
