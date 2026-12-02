<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NPopover, NTag } from 'naive-ui'
import { Ban, Plus, RotateCw } from '@lucide/vue'
import type { IssuedAPIToken, ResourceRow } from '@/api/types'
import { systemApi } from '@/api/system'
import { useAsync } from '@/composables/useAsync'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { parseDate } from '@/utils/format'
import StatusTag from '@/components/common/StatusTag.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import TagsInput from '@/components/resource/TagsInput.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import PermissionMatrix from '@/components/system/PermissionMatrix.vue'
import ApiTokenCreateModal from '@/components/system/ApiTokenCreateModal.vue'
import TokenRevealModal from '@/components/system/TokenRevealModal.vue'

const { t } = useI18n()

const page = ref<InstanceType<typeof ResourcePage> | null>(null)
const catalog = useAsync(() => systemApi.permissions())
const createShow = ref(false)
const reveal = ref<{ show: boolean; token: string; name: string; title: string }>({ show: false, token: '', name: '', title: '' })

function showToken(issued: IssuedAPIToken, title: string) {
  reveal.value = { show: true, token: issued.token, name: issued.api_token?.name ?? '', title }
  void page.value?.reload()
}

function onRevealClosed(v: boolean) {
  reveal.value.show = v
  // drop the plaintext once the dialog is closed
  if (!v) reveal.value.token = ''
}

function stateOf(row: ResourceRow): 'revoked' | 'expired' | 'active' {
  if (row.revoked_at) return 'revoked'
  const exp = parseDate(row.expires_at as string | null)
  if (exp && exp.getTime() <= Date.now()) return 'expired'
  return 'active'
}

const scopesOf = (row: ResourceRow) => (Array.isArray(row.scopes) ? (row.scopes as string[]) : [])

const overrides = computed<ResourceOverrides>(() => ({
  toolbarActions: [
    {
      key: 'create',
      label: t('tok.create'),
      icon: Plus,
      primary: true,
      perm: 'api_tokens:write',
      handler: () => {
        if (!catalog.data.value) {
          reportError(catalog.error.value ?? new Error(t('adm.catalogFailed')))
          return
        }
        createShow.value = true
      },
    },
  ],
  extraColumns: [
    {
      key: 'state',
      title: t('fields.status'),
      width: 100,
      after: 'name',
      render: (row: ResourceRow) => h(StatusTag, { value: stateOf(row) }),
    },
  ],
  columns: {
    prefix: { render: (row: ResourceRow) => h('span', { class: 'mono text-[12px]' }, row.prefix ? `${String(row.prefix)}…` : '—') },
    scopes: {
      render: (row: ResourceRow) => {
        const list = scopesOf(row)
        if (!list.length) return h('span', { class: 'text-ink-3' }, '—')
        return h(
          NPopover,
          { trigger: 'hover', placement: 'bottom-start', style: 'max-width: 420px' },
          {
            trigger: () => h('span', { class: 'num cursor-default text-[12.5px] text-ink-2' }, t('tok.scopesCount', { n: list.length })),
            default: () =>
              h(
                'div',
                { class: 'flex flex-wrap gap-1' },
                list.map((s) => h(NTag, { size: 'small', bordered: false, class: 'mono' }, () => s)),
              ),
          },
        )
      },
    },
  },
  form: {
    scopes: {
      help: t('tok.scopesHint'),
      render: ({ model }) =>
        catalog.data.value
          ? h(PermissionMatrix, {
              modelValue: Array.isArray(model.scopes) ? (model.scopes as string[]) : [],
              catalog: catalog.data.value,
              allowSuper: false,
              allowAll: false,
              'onUpdate:modelValue': (v: string[]) => (model.scopes = v),
            })
          : h(TagsInput, {
              modelValue: Array.isArray(model.scopes) ? (model.scopes as string[]) : [],
              'onUpdate:modelValue': (v: string[]) => (model.scopes = v),
            }),
    },
    allowed_cidrs: { help: t('tok.cidrHint') },
    rate_per_min: { help: t('tok.rateHint') },
    mcp: { help: t('tok.mcpHint') },
  },
  drawerWidth: 680,
  rowActions: [
    {
      key: 'rotate',
      label: t('tok.rotate'),
      icon: RotateCw,
      perm: 'api_tokens:write',
      show: (row: ResourceRow) => !row.revoked_at,
      handler: async (row: ResourceRow) => {
        const ok = await confirmDialog({ content: t('tok.rotateConfirm', { name: String(row.name ?? row.id) }) })
        if (!ok) return
        const issued = await systemApi.rotateToken(row.id)
        feedback.success(t('tok.rotated'))
        showToken(issued, t('tok.rotatedTitle'))
      },
    },
    {
      key: 'revoke',
      label: t('tok.revoke'),
      icon: Ban,
      danger: true,
      perm: 'api_tokens:write',
      show: (row: ResourceRow) => !row.revoked_at,
      handler: async (row: ResourceRow, ctx) => {
        const ok = await confirmDialog({ content: t('tok.revokeConfirm', { name: String(row.name ?? row.id) }), danger: true })
        if (!ok) return
        await systemApi.revokeToken(row.id)
        feedback.success(t('tok.revoked'))
        await ctx.reload()
      },
    },
  ],
}))
</script>

<template>
  <div>
    <ResourcePage ref="page" resource="api-tokens" :title="t('tok.title')" :overrides="overrides" />
    <ApiTokenCreateModal
      v-if="catalog.data.value"
      v-model:show="createShow"
      :catalog="catalog.data.value"
      @created="(issued) => showToken(issued, t('tok.revealTitle'))"
    />
    <TokenRevealModal
      :show="reveal.show"
      :token="reveal.token"
      :name="reveal.name"
      :title="reveal.title"
      @update:show="onRevealClosed"
    />
  </div>
</template>
