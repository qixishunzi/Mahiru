<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect } from 'naive-ui'
import { Link2 } from '@lucide/vue'
import type { ResourceRow, Subscription } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import RefLink from '@/components/common/RefLink.vue'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'
import SubscriptionDrawer from './SubscriptionDrawer.vue'
import AdminTemplateChoice from '@/components/templates/AdminTemplateChoice.vue'

// Subscriptions list with the links / tokens / preview drawer. Used by the
// subscriptions page and embedded in the user detail page.
const props = withDefaults(defineProps<{ embedded?: boolean; fixedQuery?: Record<string, string>; title?: string }>(), { embedded: false })
const { t } = useI18n()

const current = ref<Subscription | null>(null)
const drawer = ref(false)
function open(row: ResourceRow) {
  current.value = row as unknown as Subscription
  drawer.value = true
}

const OWNER_RES: Record<string, string> = { user: 'users', plan: 'plans', admin: 'admins' }

// the templates by format (a user's subscription may also use the user's own)
const templateField = (ctx: FormFieldContext) =>
  h(AdminTemplateChoice, {
    modelValue: (ctx.model.template_ids as Record<string, string> | null) ?? null,
    ownerUserId: ctx.model.owner_kind === 'user' ? (ctx.model.owner_id as string) : null,
    'onUpdate:modelValue': (v: Record<string, string>) => (ctx.model.template_ids = v),
  })

const overrides = computed<ResourceOverrides>(() => ({
  // the owner column already names its kind
  columnOrder: props.fixedQuery?.owner_kind ? ['name', 'template_ids', 'enabled'] : ['name', 'owner_id', 'template_ids', 'enabled'],
  columns: {
    owner_id: {
      width: 165,
      render: (r) => {
        const s = r as unknown as Subscription
        const res = OWNER_RES[s.owner_kind]
        return h('span', { class: 'inline-flex items-center gap-1.5' }, [
          h('span', { class: 'text-[12px] text-ink-3' }, enumLabel(s.owner_kind)),
          res ? h(RefLink, { resource: res, id: s.owner_id }) : h('span', { class: 'mono' }, s.owner_id),
        ])
      },
    },
    template_ids: {
      render: (r) => {
        const ids = Object.values((r as unknown as Subscription).template_ids ?? {})
        return ids.length
          ? h('span', { class: 'inline-flex flex-wrap gap-x-2' }, ids.map((id) => h(RefLink, { resource: 'subscription-templates', id })))
          : h('span', { class: 'text-ink-3' }, t('uc.tpl.useDefault'))
      },
    },
    enabled: { width: 92 },
    entitlement_ids: {
      render: (r) => {
        const ids = (r as unknown as Subscription).entitlement_ids ?? []
        return ids.length
          ? h('span', { class: 'num text-ink-2' }, String(ids.length))
          : h('span', { class: 'text-ink-3' }, t('sub.entitlementsAll'))
      },
    },
  },
  extraColumns: [
    {
      key: 'links',
      title: '',
      width: 112,
      render: (r) =>
        h(
          NButton,
          { size: 'small', secondary: true, onClick: () => open(r) },
          { icon: () => h(Link2, { size: 14 }), default: () => t('sub.open') },
        ),
    },
  ],
  rowActions: [{ key: 'links', label: t('sub.open'), icon: Link2, handler: (row) => open(row) }],
  // which of the owner's plans a subscription carries is not typed as ids here (empty = all of them)
  form: props.fixedQuery?.owner_kind
    ? {
        owner_kind: { hidden: () => true },
        owner_id: { hidden: () => true },
        entitlement_ids: { hidden: () => true },
        template_id: { hidden: () => true },
        template_ids: { render: templateField },
      }
    : {
        entitlement_ids: { hidden: () => true },
        template_id: { hidden: () => true },
        template_ids: { render: templateField },
        owner_kind: {
          render: (ctx: FormFieldContext) =>
            h(NSelect, {
              value: (ctx.model.owner_kind as string) || null,
              disabled: ctx.mode === 'edit',
              options: (ctx.field.enum ?? ['user', 'admin']).map((v) => ({ label: enumLabel(v), value: v })),
              onUpdateValue: (v: string) => {
                if (v !== ctx.model.owner_kind) ctx.model.owner_id = ''
                ctx.model.owner_kind = v
              },
            }),
        },
        // owner_id is a plain id on the backend; pick it from the owner's resource
        owner_id: {
          render: (ctx: FormFieldContext) => {
            const res = OWNER_RES[(ctx.model.owner_kind as string) || 'user']
            return res
              ? h(RefSelect, {
                  key: res,
                  resource: res,
                  modelValue: (ctx.model.owner_id as string) || null,
                  disabled: ctx.mode === 'edit',
                  'onUpdate:modelValue': (v: string | string[] | null) => (ctx.model.owner_id = typeof v === 'string' ? v : ''),
                })
              : h(NInput, {
                  value: (ctx.model.owner_id as string) ?? '',
                  disabled: ctx.mode === 'edit',
                  onUpdateValue: (v: string) => (ctx.model.owner_id = v),
                })
          },
        },
      },
}))
</script>

<template>
  <div>
    <ResourcePage resource="subscriptions" :title="title" :embedded="embedded" :fixed-query="fixedQuery" :overrides="overrides" />
    <SubscriptionDrawer v-model:show="drawer" :subscription="current" />
  </div>
</template>
