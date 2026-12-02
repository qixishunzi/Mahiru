<script setup lang="ts">
import { computed, h, ref, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import { FileCode2, Network, Plus, RotateCcw, Settings2, Trash2 } from '@lucide/vue'
import type { SubscriptionTemplate, UserSubscriptionView } from '@/api/types'
import { billingApi } from '@/api/billing'
import { resourceApi } from '@/api/resources'
import { useAuthStore } from '@/stores/auth'
import { useAsync } from '@/composables/useAsync'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import QrCodeDialog from '@/components/common/QrCodeDialog.vue'
import SubscriptionCard from '@/components/subscription/SubscriptionCard.vue'
import SubscriptionConfigDialog from '@/components/subscription/SubscriptionConfigDialog.vue'
import SubscriptionGroupsDialog from '@/components/subscription/SubscriptionGroupsDialog.vue'
import { subConfigApi } from '@/api/subconfig'
import AdminSubscriptionDialog from '@/components/subscription/AdminSubscriptionDialog.vue'

// The administrator's own subscriptions; a user's are managed on the user's
// page (用户 → 订阅).
const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('subscriptions:write'))
const state = useAsync((s) => billingApi.mySubscriptions(s))
const subs = computed(() => state.data.value ?? [])

const templates = ref<SubscriptionTemplate[]>([])
resourceApi
  .all<SubscriptionTemplate>('subscription-templates')
  .then((r) => (templates.value = r))
  .catch(() => undefined)
function templateLine(s: UserSubscriptionView): string {
  return Object.values(s.template_ids ?? {})
    .map((id) => templates.value.find((x) => x.id === id)?.name)
    .filter((n): n is string => !!n)
    .map((n) => n.split(/[（(]/)[0]!.trim() || n) // "分地区（Surge）" → "分地区": one family
    .filter((n, i, all) => all.indexOf(n) === i)
    .join(' · ')
}

const qr = ref<{ text: string; title: string } | null>(null)
const qrShow = ref(false)
const editing = ref<UserSubscriptionView | null>(null)
const editShow = ref(false)
function openEdit(s: UserSubscriptionView | null) {
  editing.value = s
  editShow.value = true
}

// 编辑配置 / 编辑节点
const cfgApi = subConfigApi('admin')
const cfgSub = ref<UserSubscriptionView | null>(null)
const cfgShow = ref(false)
const groupsShow = ref(false)

const menuIcon = (c: Component) => () => h(c, { size: 15 })
function menu(s: UserSubscriptionView) {
  if (!canWrite.value) return []
  return [
    { key: 'edit', label: t('uc.subs.edit'), icon: menuIcon(Settings2) },
    { key: 'config', label: t('subcfg.editConfig'), icon: menuIcon(FileCode2) },
    { key: 'groups', label: t('subcfg.editNodes'), icon: menuIcon(Network) },
    { key: 'reset', label: t('uc.subs.reset'), icon: menuIcon(RotateCcw) },
    { key: 'delete', label: t('uc.subs.delete'), icon: menuIcon(Trash2), props: { style: 'color: var(--m-danger)' } },
  ].map((o) => ({ ...o, key: `${o.key}:${s.id}` }))
}

async function onAction(s: UserSubscriptionView, key: string) {
  const action = key.split(':')[0]
  if (action === 'edit') return openEdit(s)
  if (action === 'config' || action === 'groups') {
    cfgSub.value = s
    if (action === 'config') cfgShow.value = true
    else groupsShow.value = true
    return
  }
  const reset = action === 'reset'
  const ok = await confirmDialog({
    content: reset ? t('uc.subs.resetConfirm') : t('uc.subs.deleteConfirm', { name: s.name }),
    danger: true,
    positiveText: reset ? t('uc.subs.reset') : t('uc.subs.delete'),
  })
  if (!ok) return
  try {
    if (reset) await billingApi.rotateSubscriptionToken(s.id)
    else await resourceApi.remove('subscriptions', s.id)
    feedback.success(reset ? t('uc.subs.resetDone') : t('uc.subs.deleted'))
    await state.run()
  } catch (e) {
    reportError(e)
  }
}
</script>

<template>
  <div>
    <PageHeader :title="t('nav.items.subscriptions')">
      <NButton v-if="canWrite" type="primary" @click="openEdit(null)">
        <template #icon><Plus :size="15" /></template>
        {{ t('uc.subs.create') }}
      </NButton>
    </PageHeader>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :empty="!!state.data.value && !state.data.value.length"
      :empty-title="t('uc.subs.noSubs')"
      path="/api/v1/admin/my-subscriptions"
      @retry="state.run"
    >
      <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
        <SubscriptionCard
          v-for="s in subs"
          :key="s.id"
          :sub="s"
          :subtitle="templateLine(s)"
          :menu="menu(s)"
          @action="(k: string) => onAction(s, k)"
          @qr="(text: string) => ((qr = { text, title: s.name }), (qrShow = true))"
        />
      </div>
    </AsyncState>
    <QrCodeDialog v-if="qr" v-model:show="qrShow" :text="qr.text" :title="qr.title" />
    <SubscriptionConfigDialog v-model:show="cfgShow" :api="cfgApi" :subscription-id="cfgSub?.id ?? null" :name="cfgSub?.name ?? ''" @saved="state.run" />
    <SubscriptionGroupsDialog v-model:show="groupsShow" :api="cfgApi" :subscription-id="cfgSub?.id ?? null" :name="cfgSub?.name ?? ''" @saved="state.run" />
    <AdminSubscriptionDialog
      v-model:show="editShow"
      :subscription-id="editing?.id"
      :name="editing?.name"
      :value="editing?.template_ids ?? null"
      :enabled="editing?.enabled ?? true"
      @saved="state.run"
    />
  </div>
</template>
