<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect } from 'naive-ui'
import { Send } from '@lucide/vue'
import type { ResourceRow } from '@/api/types'
import { CHANNEL_FIELDS, CHANNEL_KINDS, configApi } from '@/api/config'
import { feedback } from '@/services/feedback'
import { tOr } from '@/i18n'
import { enumLabel } from '@/utils/labels'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { FormModel, ResourceOverrides } from '@/components/resource/types'
import KindConfigEditor from '@/components/config/KindConfigEditor.vue'
import { channelTarget, defaultConfig, normalizeConfig } from '@/components/config/configHelpers'

const { t } = useI18n()

const fieldsOf = (kind: unknown) => CHANNEL_FIELDS[String(kind)] ?? []
const configOf = (v: unknown) => (v && typeof v === 'object' ? (v as Record<string, string>) : null)
const cfgLabel = (kind: unknown, name: string) => tOr(`notif.cfg.${String(kind)}.${name}`, name)
const cfgHint = (kind: unknown, name: string) => tOr(`notif.hint.${String(kind)}.${name}`, '') || undefined

function setKind(model: FormModel, kind: string) {
  if (model.kind === kind) return
  model.kind = kind
  model.config = defaultConfig(fieldsOf(kind))
}

const overrides = computed<ResourceOverrides>(() => ({
  defaults: () => ({ kind: 'telegram', config: defaultConfig(fieldsOf('telegram')), enabled: true }),
  extraColumns: [
    {
      key: 'target',
      title: t('notif.target'),
      render: (row: ResourceRow) => {
        const s = channelTarget(String(row.kind ?? ''), configOf(row.config))
        return s ? h('span', { class: 'mono block max-w-[260px] truncate text-[12px]', title: s }, s) : h('span', { class: 'text-ink-3' }, '—')
      },
    },
  ],
  columns: {
    config: { hidden: true },
  },
  form: {
    kind: {
      render: ({ model, mode, field }) =>
        h(NSelect, {
          value: (model.kind as string) || null,
          options: CHANNEL_KINDS.map((k) => ({ label: enumLabel(k), value: k })),
          disabled: mode === 'edit' && !!field.immutable,
          'onUpdate:value': (v: string) => setKind(model, v),
        }),
    },
    config: {
      render: ({ model }) =>
        fieldsOf(model.kind).length
          ? h(KindConfigEditor, {
              fields: fieldsOf(model.kind),
              modelValue: normalizeConfig(fieldsOf(model.kind), configOf(model.config)),
              labelOf: (n: string) => cfgLabel(model.kind, n),
              hintOf: (n: string) => cfgHint(model.kind, n),
              'onUpdate:modelValue': (v: Record<string, string>) => (model.config = v),
            })
          : h('div', { class: 'rounded-md bg-surface-2 px-3 py-2 text-[12.5px] text-ink-3' }, t('notif.inappHint')),
    },
  },
  rowActions: [
    {
      key: 'test',
      label: t('notif.test'),
      icon: Send,
      perm: 'notifications:write',
      show: (row: ResourceRow) => row.enabled !== false,
      handler: async (row: ResourceRow) => {
        const r = await configApi.testChannel(row.id)
        if (r && r.ok === false) {
          feedback.error(typeof r.error === 'string' && r.error ? r.error : t('common.failed'))
          return
        }
        feedback.success(t('notif.testSent'))
      },
    },
  ],
}))
</script>

<template>
  <div>
    <ResourcePage resource="notification-channels" embedded :overrides="overrides" />
  </div>
</template>
