<script setup lang="ts">
import { computed, h, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect, NTabPane, NTabs, NTimePicker } from 'naive-ui'
import type { AlertCondition, ResourceRow } from '@/api/types'
import { ALERT_EVENTS, alertEventSpec } from '@/api/config'
import { useQueryParam } from '@/composables/useQueryParam'
import { useAuthStore } from '@/stores/auth'
import { tOr } from '@/i18n'
import { enumLabel } from '@/utils/labels'
import { formatDuration } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import type { FormModel, ResourceOverrides } from '@/components/resource/types'
import AlertConditionEditor from '@/components/config/AlertConditionEditor.vue'
import AlertHistory from '@/components/config/AlertHistory.vue'
import { isClock } from '@/components/config/configHelpers'
import NotificationChannelsPanel from '@/components/system/NotificationChannelsPanel.vue'

const { t } = useI18n()
const auth = useAuthStore()
const tab = useQueryParam('tab', 'rules')

// Alert rules, their history, the channels they notify and user-facing announcements.
const tabs = computed(() => {
  const out: { name: string; label: string }[] = []
  if (auth.can('alerts:read')) {
    out.push({ name: 'rules', label: t('alert.tabRules') })
    out.push({ name: 'history', label: t('alert.tabHistory') })
  }
  if (auth.can('notifications:read')) out.push({ name: 'channels', label: t('alert.tabChannels') })
  return out
})
watchEffect(() => {
  if (tabs.value.length && !tabs.value.some((x) => x.name === tab.value)) tab.value = tabs.value[0]!.name
})

const SEVERITIES = ['info', 'warning', 'critical']
const TEMPLATE_VARS = '{{.Title}} {{.Subject}} {{.Message}} {{.Severity}} {{.Event.Subject}} {{.Event.Message}} {{.Resolved}}'

const eventLabel = (id: string) => tOr(`alert.events.${id}`, id)
const eventOptions = computed(() => ALERT_EVENTS.map((e) => ({ label: `${eventLabel(e.id)}`, value: e.id })))

function conditionSummary(event: string, c: AlertCondition | null | undefined): string {
  const cond = c ?? {}
  const spec = alertEventSpec(event)
  const kind = spec?.kind
  const parts: string[] = []
  if (cond.metric || cond.threshold !== undefined) {
    const rawMetric = cond.metric || spec?.metrics?.[0] || ''
    const metric = rawMetric ? tOr(`alert.metrics.${rawMetric}`, rawMetric) : ''
    parts.push(`${metric} ${cond.op ?? '>='} ${cond.threshold ?? ''}`.trim())
    if (cond.duration_sec) parts.push(t('alert.forDuration', { d: formatDuration(cond.duration_sec) }))
  }
  if (cond.days_before !== undefined) parts.push(t('alert.daysBeforeSummary', { n: cond.days_before }))
  if (cond.percent !== undefined) parts.push(t('alert.percentSummary', { n: cond.percent }))
  if (!parts.length && kind === 'event') return t('alert.onEvent')
  return parts.join(' · ')
}

function setEvent(model: FormModel, v: string) {
  if (model.event !== v) {
    const spec = alertEventSpec(v)
    if (spec?.kind === 'threshold') {
      model.condition = { metric: spec.metrics?.[0], op: '>=', threshold: 90, duration_sec: 60 }
    } else if (spec?.kind === 'days') {
      model.condition = { days_before: 7 }
    } else if (spec?.kind === 'percent') {
      model.condition = { percent: 90 }
    } else {
      model.condition = {}
    }
  }
  model.event = v
}

const clockInput = (model: FormModel, key: 'quiet_start' | 'quiet_end') =>
  h(NTimePicker, {
    formattedValue: isClock(String(model[key] ?? '')) && model[key] ? String(model[key]) : null,
    valueFormat: 'HH:mm',
    format: 'HH:mm',
    clearable: true,
    class: 'w-full',
    'onUpdate:formattedValue': (v: string | null) => (model[key] = v ?? ''),
  })

const ruleOverrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 600,
  defaults: () => ({ severity: 'warning', cooldown_sec: 1800, notify_resolve: true, enabled: true, condition: {}, channel_ids: [] }),
  columns: {
    event: {
      render: (row: ResourceRow) =>
        h('span', { class: 'flex flex-col leading-tight' }, [
          h('span', null, eventLabel(String(row.event ?? ''))),
          h('span', { class: 'mono text-[11px] text-ink-3' }, String(row.event ?? '')),
        ]),
    },
    condition: {
      render: (row: ResourceRow) =>
        h('span', { class: 'text-[12.5px] text-ink-2' }, conditionSummary(String(row.event ?? ''), row.condition as AlertCondition) || '—'),
    },
    cooldown_sec: { render: (row: ResourceRow) => h('span', { class: 'num' }, formatDuration(Number(row.cooldown_sec) || 0)) },
  },
  formOrder: [
    'name',
    'severity',
    'event',
    'condition',
    'channel_ids',
    'cooldown_sec',
    'group_key',
    'quiet_start',
    'quiet_end',
    'notify_resolve',
    'enabled',
    'template',
  ],
  form: {
    event: {
      help: t('alert.eventHint'),
      render: ({ model, mode, field }) =>
        h(NSelect, {
          value: (model.event as string) || null,
          // The meta enum (backend catalogue) wins; the local list is a fallback.
          options: field.enum?.length
            ? field.enum.filter((id) => id !== '').map((id) => ({ label: eventLabel(id), value: id }))
            : eventOptions.value,
          filterable: true,
          tag: !field.enum?.length,
          disabled: mode === 'edit' && !!field.immutable,
          'onUpdate:value': (v: string) => setEvent(model, v),
        }),
    },
    condition: {
      render: ({ model }) =>
        h(AlertConditionEditor, {
          modelValue: (model.condition as AlertCondition | null) ?? {},
          event: (model.event as string) || null,
          'onUpdate:modelValue': (v: AlertCondition) => (model.condition = v),
        }),
    },
    severity: { options: SEVERITIES.map((s) => ({ label: enumLabel(s), value: s })) },
    channel_ids: {
      render: ({ model }) =>
        h(RefSelect, {
          resource: 'notification-channels',
          multiple: true,
          modelValue: Array.isArray(model.channel_ids) ? (model.channel_ids as string[]) : [],
          'onUpdate:modelValue': (v: string | string[] | null) => (model.channel_ids = (v as string[] | null) ?? []),
        }),
    },
    cooldown_sec: { help: t('alert.cooldownHint') },
    quiet_start: { half: true, help: t('alert.quietHint'), render: ({ model }) => clockInput(model, 'quiet_start') },
    quiet_end: { half: true, render: ({ model }) => clockInput(model, 'quiet_end') },
    group_key: { help: t('alert.groupKeyHint') },
    template: {
      help: `${t('alert.templateHint')} ${TEMPLATE_VARS}`,
      render: ({ model }) =>
        h(NInput, {
          type: 'textarea',
          class: 'mono',
          rows: 4,
          value: String(model.template ?? ''),
          inputProps: { spellcheck: false },
          'onUpdate:value': (v: string) => (model.template = v),
        }),
    },
  },
}))
</script>

<template>
  <div>
    <PageHeader :title="t('alert.title')" />
    <NTabs v-model:value="tab" type="segment" size="small" animated class="m-sub-tabs">
      <NTabPane v-for="x in tabs" :key="x.name" :name="x.name" :tab="x.label" display-directive="if">
        <div class="pt-3">
          <ResourcePage v-if="x.name === 'rules'" resource="alert-rules" embedded :overrides="ruleOverrides" />
          <AlertHistory v-else-if="x.name === 'history'" />
          <NotificationChannelsPanel v-else-if="x.name === 'channels'" />
        </div>
      </NTabPane>
    </NTabs>
  </div>
</template>
