<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect, NTag } from 'naive-ui'
import type { ResourceRow, RouteMatch, UserExitBinding } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import { tOr } from '@/i18n'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefLink from '@/components/common/RefLink.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import RouteMatchEditor from '@/components/network/RouteMatchEditor.vue'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'

// Dedicated exits for a user, user group or plan (NETWORK.md). Bindings are
// compiled into user-scoped routing rules; the fallback outbound becomes a
// failover group.

const { t } = useI18n()
const asExit = (r: ResourceRow) => r as unknown as UserExitBinding

const SUBJECT_RES: Record<string, string> = { user: 'users', plan: 'plans' }
const EXIT_RES: Record<string, string> = { outbound: 'outbounds', node: 'nodes', chain: 'forward-chains' }

const val = (c: FormFieldContext, k: string) => String(c.model[k] ?? '')

const overrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 620,
  defaults: () => ({ subject_kind: 'user', exit_kind: 'outbound', scope: 'all', enabled: true, priority: 100 }),
  columns: {
    subject_kind: { hidden: true },
    subject_id: {
      title: t('uexit.subject'),
      render: (row) => {
        const x = asExit(row)
        const res = SUBJECT_RES[x.subject_kind]
        return h('span', { class: 'inline-flex items-center gap-1.5' }, [
          h(NTag, { size: 'tiny', bordered: false }, () => enumLabel(x.subject_kind)),
          res ? h(RefLink, { resource: res, id: x.subject_id }) : h('span', { class: 'mono' }, x.subject_id),
        ])
      },
    },
    exit_kind: { hidden: true },
    exit_ref_id: {
      title: t('uexit.exit'),
      render: (row) => {
        const x = asExit(row)
        const res = EXIT_RES[x.exit_kind]
        const target = res
          ? h(RefLink, { resource: res, id: x.exit_ref_id || null })
          : h('span', { class: 'mono text-[12px]' }, x.exit_kind === 'egress_ip' ? x.egress_ip : x.interface)
        return h('span', { class: 'inline-flex items-center gap-1.5' }, [
          h(NTag, { size: 'tiny', bordered: false }, () => tOr(`uexit.exitKinds.${x.exit_kind}`, enumLabel(x.exit_kind))),
          target,
        ])
      },
    },
    scope: {
      render: (row) => {
        const sc = String(row.scope || 'all')
        return h('span', { class: 'text-ink-2' }, tOr(`uexit.scopes.${sc}`, enumLabel(sc)))
      },
    },
    created_by_user: {
      width: 110,
      render: (row) => (row.created_by_user ? h(NTag, { size: 'small', bordered: false, type: 'info' }, () => t('uexit.selfService')) : h('span', { class: 'text-ink-3' }, '—')),
    },
  },
  form: {
    subject_kind: {
      help: t('uexit.subjectKindHint'),
      render: (c) =>
        h(NSelect, {
          value: val(c, 'subject_kind') || null,
          disabled: c.mode === 'edit' && !!c.field.immutable,
          options: (c.field.enum ?? ['user', 'plan']).map((v) => ({ label: enumLabel(v, c.field.name), value: v })),
          onUpdateValue: (v: string | null) => {
            const next = v ?? ''
            if (next !== c.model.subject_kind) c.model.subject_id = null
            c.model.subject_kind = next
          },
        }),
    },
    subject_id: {
      label: t('uexit.subject'),
      render: (c) =>
        h(RefSelect, {
          key: val(c, 'subject_kind'),
          resource: SUBJECT_RES[val(c, 'subject_kind')] ?? 'users',
          modelValue: (c.model.subject_id as string | null) || null,
          'onUpdate:modelValue': (v: string | string[] | null) => {
            c.model.subject_id = typeof v === 'string' ? v : ''
          },
        }),
    },
    exit_kind: {
      help: t('uexit.exitKindHint'),
      render: (c) =>
        h(NSelect, {
          value: val(c, 'exit_kind') || null,
          disabled: c.mode === 'edit' && !!c.field.immutable,
          options: (c.field.enum ?? ['outbound', 'node', 'chain', 'egress_ip', 'interface']).map((v) => ({
            label: tOr(`uexit.exitKinds.${v}`, enumLabel(v, c.field.name)),
            value: v,
          })),
          onUpdateValue: (v: string | null) => {
            const next = v ?? ''
            if (next !== c.model.exit_kind) c.model.exit_ref_id = null
            c.model.exit_kind = next
          },
        }),
    },
    exit_ref_id: {
      label: t('uexit.exit'),
      hidden: (c) => !EXIT_RES[val(c, 'exit_kind')],
      render: (c) =>
        h(RefSelect, {
          key: val(c, 'exit_kind'),
          resource: EXIT_RES[val(c, 'exit_kind')] ?? 'outbounds',
          modelValue: (c.model.exit_ref_id as string | null) || null,
          'onUpdate:modelValue': (v: string | string[] | null) => {
            c.model.exit_ref_id = typeof v === 'string' ? v : ''
          },
        }),
    },
    egress_ip: { hidden: (c) => val(c, 'exit_kind') !== 'egress_ip', help: t('uexit.egressHint') },
    interface: { hidden: (c) => val(c, 'exit_kind') !== 'interface' },
    scope: { help: t('uexit.scopeHint') },
    match: {
      hidden: (c) => val(c, 'scope') !== 'match',
      label: t('fields.match'),
      render: (c) =>
        h(RouteMatchEditor, {
          modelValue: (c.model.match as RouteMatch | null) ?? null,
          'onUpdate:modelValue': (v: RouteMatch) => {
            c.model.match = v
          },
        }),
    },
    node_ids: { hidden: (c) => val(c, 'scope') !== 'nodes' },
    fallback_outbound_id: { help: t('uexit.fallbackHint') },
    priority: { help: t('uexit.priorityHint') },
  },
}))
</script>

<template>
  <ResourcePage resource="user-exits" :title="t('nav.items.userExits')" :overrides="overrides" />
</template>
