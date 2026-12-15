<script setup lang="ts">
import { computed, h, ref, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NButton } from 'naive-ui'
import { BookOpen, FileCode2, Network, Plus, RotateCcw, Settings2, Trash2 } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import { ucTemplateApi, type UserTemplate } from '@/api/templates'
import type { UserSubscriptionView } from '@/api/types'
import { useAsync } from '@/composables/useAsync'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import QrCodeDialog from '@/components/common/QrCodeDialog.vue'
import SubscriptionCard from '@/components/subscription/SubscriptionCard.vue'
import SubscriptionConfigDialog from '@/components/subscription/SubscriptionConfigDialog.vue'
import SubscriptionGroupsDialog from '@/components/subscription/SubscriptionGroupsDialog.vue'
import { subConfigApi } from '@/api/subconfig'
import SubscriptionTemplateDialog from '@/components/templates/SubscriptionTemplateDialog.vue'

const { t } = useI18n()
const router = useRouter()
const state = useAsync((s) => ucApi.subscriptions(s))
const subs = computed(() => state.data.value ?? [])
const canCreate = computed(() => subs.value.length < (subs.value[0]?.max ?? 10))

// template names for the cards' second line
const templates = ref<UserTemplate[]>([])
ucTemplateApi
  .list()
  .then((r) => (templates.value = r.templates ?? []))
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

// new subscription (null) or the settings of one
const editing = ref<UserSubscriptionView | null>(null)
const editShow = ref(false)
function openEdit(s: UserSubscriptionView | null) {
  editing.value = s
  editShow.value = true
}

// 编辑配置 / 编辑节点
const cfgApi = subConfigApi('user')
const cfgSub = ref<UserSubscriptionView | null>(null)
const cfgShow = ref(false)
const groupsShow = ref(false)

const menuIcon = (c: Component) => () => h(c, { size: 15 })
function menu(s: UserSubscriptionView) {
  return [
    { key: 'edit', label: t('uc.subs.edit'), icon: menuIcon(Settings2) },
    { key: 'config', label: t('subcfg.editConfig'), icon: menuIcon(FileCode2) },
    { key: 'groups', label: t('subcfg.editNodes'), icon: menuIcon(Network) },
    { key: 'reset', label: t('uc.subs.reset'), icon: menuIcon(RotateCcw) },
    ...(subs.value.length > 1 ? [{ key: 'delete', label: t('uc.subs.delete'), icon: menuIcon(Trash2), props: { style: 'color: var(--m-danger)' } }] : []),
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
  if (action === 'reset') {
    if (!(await confirmDialog({ content: t('uc.subs.resetConfirm'), danger: true, positiveText: t('uc.subs.reset') }))) return
    try {
      await ucApi.resetSubscription(s.id)
      feedback.success(t('uc.subs.resetDone'))
      await state.run()
    } catch (e) {
      reportError(e)
    }
    return
  }
  if (action === 'delete') {
    if (!(await confirmDialog({ content: t('uc.subs.deleteConfirm', { name: s.name }), danger: true, positiveText: t('uc.subs.delete') }))) return
    try {
      await ucApi.deleteSubscription(s.id)
      feedback.success(t('uc.subs.deleted'))
      await state.run()
    } catch (e) {
      reportError(e)
    }
  }
}

function onSaved() {
  void state.run()
  ucTemplateApi
    .list()
    .then((r) => (templates.value = r.templates ?? []))
    .catch(() => undefined)
}
</script>

<template>
  <div>
    <PageHeader :title="t('uc.subs.title')">
      <NButton secondary @click="router.push({ name: 'user-tutorial' })">
        <template #icon><BookOpen :size="15" /></template>
        {{ t('uc.nav.tutorial') }}
      </NButton>
      <NButton type="primary" :disabled="!canCreate" @click="openEdit(null)">
        <template #icon><Plus :size="15" /></template>
        {{ t('uc.subs.create') }}
      </NButton>
    </PageHeader>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :empty="!!state.data.value && !state.data.value.length"
      :empty-title="t('uc.subs.noSubs')"
      path="/api/v1/user/subscriptions"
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
    <SubscriptionTemplateDialog
      v-model:show="editShow"
      :subscription-id="editing?.id"
      :name="editing?.name"
      :value="editing?.template_ids ?? null"
      @saved="onSaved"
    />
  </div>
</template>
