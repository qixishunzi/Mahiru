<script setup lang="ts">
import { computed, h, ref, shallowRef, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NTabPane, NTabs, NTag } from 'naive-ui'
import { Copy, KeyRound } from '@lucide/vue'
import type { PermissionCatalog, ResourceMeta, ResourceRow } from '@/api/types'
import { systemApi } from '@/api/system'
import { useAuthStore } from '@/stores/auth'
import { useQueryParam } from '@/composables/useQueryParam'
import PageHeader from '@/components/common/PageHeader.vue'
import AccountAvatar, { adminEntityAvatarUrl } from '@/components/common/AccountAvatar.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import ResourceForm from '@/components/resource/ResourceForm.vue'
import TagsInput from '@/components/resource/TagsInput.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import PasswordResetModal from '@/components/system/PasswordResetModal.vue'
import PermissionMatrix from '@/components/system/PermissionMatrix.vue'

const { t } = useI18n()
const auth = useAuthStore()
const tab = useQueryParam('tab', 'admins')

const tabs = computed(() => {
  const out: { name: string; label: string }[] = []
  if (auth.can('admins:read')) out.push({ name: 'admins', label: t('adm.tabAdmins') })
  if (auth.can('roles:read')) out.push({ name: 'roles', label: t('adm.tabRoles') })
  return out
})

watchEffect(() => {
  if (tabs.value.length && !tabs.value.some((x) => x.name === tab.value)) {
    tab.value = tabs.value[0]!.name
  }
})

const catalog = shallowRef<PermissionCatalog | null>(null)
const catalogError = ref(false)
watchEffect(() => {
  if (auth.can('roles:read') && !catalog.value && !catalogError.value) {
    systemApi
      .permissions()
      .then((c) => {
        catalog.value = c
      })
      .catch(() => {
        catalogError.value = true
      })
  }
})

const adminsPage = ref<InstanceType<typeof ResourcePage> | null>(null)
const adminMeta = shallowRef<ResourceMeta | null>(null)
const adminCreateShow = ref(false)
const reset = ref<{ show: boolean; id: string | null; username: string; intro?: string; title?: string }>({
  show: false,
  id: null,
  username: '',
})

function openReset(row: ResourceRow, intro?: string, title?: string) {
  reset.value = { show: true, id: row.id, username: String(row.username ?? ''), intro, title }
}

function onAdminCreated(row: ResourceRow) {
  void adminsPage.value?.reload()
  openReset(row, t('adm.newAdminHint'), t('adm.newAdminTitle'))
}

const adminOverrides = computed<ResourceOverrides>(() => ({
  create: (ctx) => {
    adminMeta.value = ctx.meta
    adminCreateShow.value = true
  },
  columns: {
    username: {
      render: (row: ResourceRow) =>
        h('span', { class: 'flex min-w-0 items-center gap-2' }, [
          h(AccountAvatar, {
            username: String(row.username ?? ''),
            src: adminEntityAvatarUrl('admin', row.id, typeof row.avatar_version === 'number' ? row.avatar_version : 0),
            size: 24,
          }),
          h(
            'a',
            {
              href: '#',
              class: 'm-link truncate font-medium',
              onClick: (e: MouseEvent) => {
                e.preventDefault()
                adminsPage.value?.openEdit(row)
              },
            },
            String(row.username ?? ''),
          ),
          row.id === auth.me?.id ? h(NTag, { size: 'tiny', bordered: false, type: 'warning' }, () => t('adm.you')) : null,
        ]),
    },
  },
  rowActions: [
    {
      key: 'reset-password',
      label: t('adm.resetPassword'),
      icon: KeyRound,
      perm: 'admins:write',
      handler: (row: ResourceRow) => openReset(row),
    },
  ],
}))

const roleOverrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 680,
  columns: {
    permissions: {
      render: (row: ResourceRow) => {
        const perms = Array.isArray(row.permissions) ? (row.permissions as string[]) : []
        return h(
          'span',
          { class: 'num text-[12.5px] text-ink-2' },
          perms.includes('*') ? t('adm.allPermissions') : t('adm.permCount', { n: perms.length }),
        )
      },
    },
  },
  form: {
    permissions: {
      render: ({ model, mode, row }) => {
        const readonly = mode === 'edit' && !!row?.builtin
        const val = Array.isArray(model.permissions) ? (model.permissions as string[]) : []
        if (catalog.value) {
          return h(PermissionMatrix, {
            modelValue: val,
            catalog: catalog.value,
            disabled: readonly,
            'onUpdate:modelValue': (v: string[]) => (model.permissions = v),
          })
        }
        return h('div', { class: 'flex w-full flex-col gap-2' }, [
          catalogError.value ? h(NAlert, { type: 'warning', showIcon: false }, () => t('adm.catalogFailed')) : null,
          h(TagsInput, {
            modelValue: val,
            disabled: readonly,
            'onUpdate:modelValue': (v: string[]) => (model.permissions = v),
          }),
        ])
      },
    },
  },
  formExtra: ({ mode, row }) =>
    mode === 'edit' && row?.builtin ? h(NAlert, { type: 'info', showIcon: false, class: 'mt-2' }, () => t('adm.builtinReadonly')) : null,
  rowActions: [
    {
      key: 'duplicate',
      label: t('adm.duplicate'),
      icon: Copy,
      perm: 'roles:write',
      handler: (row: ResourceRow, ctx) => {
        ctx.openCreate({
          name: t('adm.copyName', { name: String(row.name ?? '') }),
          description: String(row.description ?? ''),
          permissions: Array.isArray(row.permissions) ? [...(row.permissions as string[])] : [],
        })
      },
    },
  ],
}))
</script>

<template>
  <div>
    <PageHeader :title="t('adm.title')" />
    <NTabs v-if="tabs.length > 1" v-model:value="tab" type="segment" size="small" animated class="m-sub-tabs">
      <NTabPane v-for="x in tabs" :key="x.name" :name="x.name" :tab="x.label" display-directive="if">
        <div class="pt-3">
          <ResourcePage v-if="x.name === 'admins'" ref="adminsPage" resource="admins" embedded :overrides="adminOverrides" />
          <ResourcePage v-else-if="x.name === 'roles'" resource="roles" embedded :overrides="roleOverrides" />
        </div>
      </NTabPane>
    </NTabs>
    <ResourcePage v-else-if="tab === 'roles'" resource="roles" embedded :overrides="roleOverrides" />
    <ResourcePage v-else ref="adminsPage" resource="admins" embedded :overrides="adminOverrides" />

    <ResourceForm
      v-if="adminMeta"
      v-model:show="adminCreateShow"
      resource="admins"
      :meta="adminMeta"
      :overrides="adminOverrides"
      mode="create"
      :row="null"
      @saved="onAdminCreated"
    />
    <PasswordResetModal
      v-model:show="reset.show"
      :admin-id="reset.id"
      :username="reset.username"
      :intro="reset.intro"
      :title="reset.title"
    />
  </div>
</template>
