<script setup lang="ts">
import { computed, h, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTag } from 'naive-ui'
import { KeyRound } from '@lucide/vue'
import type { ResourceMeta, ResourceRow } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import PageHeader from '@/components/common/PageHeader.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import ResourceForm from '@/components/resource/ResourceForm.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import PasswordResetModal from '@/components/system/PasswordResetModal.vue'

// Administrators. There are only two kinds of account in Mahiru: users and
// administrators; every administrator can manage everything.
const { t } = useI18n()
const auth = useAuthStore()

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
        h('span', { class: 'flex min-w-0 items-center gap-1.5' }, [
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
</script>

<template>
  <div>
    <PageHeader :title="t('adm.title')" />
    <ResourcePage ref="adminsPage" resource="admins" embedded :overrides="adminOverrides" />

    <ResourceForm
      v-if="adminMeta"
      v-model:show="adminCreateShow"
      resource="admins"
      :meta="adminMeta"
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
