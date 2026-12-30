<script setup lang="ts">
import { protocolName } from '@/components/network/display'
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, NForm, NFormItem, NInput, NModal, NSelect, type DataTableColumns } from 'naive-ui'
import { Plus } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import type { UserForwardRule } from '@/api/types'
import { useAsync } from '@/composables/useAsync'
import { useUserAuthStore } from '@/stores/userAuth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { isApiError } from '@/api/client'
import { enumLabel } from '@/utils/labels'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import SelfServiceGate from '@/components/user/SelfServiceGate.vue'
import { stackColumns } from '@/utils/stackColumns'
import { useBreakpoint } from '@/composables/useBreakpoint'

const { t } = useI18n()
const { isMobile } = useBreakpoint()
const ua = useUserAuthStore()
const rules = useAsync((s) => ucApi.forwardRules(s))
const nodes = useAsync((s) => ucApi.nodes(s))
const servers = useAsync((s) => ucApi.forwardServers(s))
const serverOptions = computed(() =>
  (servers.data.value ?? []).map((x) => ({ label: x.region ? `${x.name} · ${x.region}` : x.name, value: x.id })),
)
const nodeName = (id?: string) => nodes.data.value?.find((n) => n.id === id)?.name ?? id ?? '—'

const show = ref(false)
const saving = ref(false)
const form = ref({ name: '', server_id: null as string | null, node_id: null as string | null, protocol: 'tcp' })
const errors = ref<Record<string, string>>({})

function openCreate() {
  form.value = { name: '', server_id: null, node_id: null, protocol: 'tcp' }
  void servers.run()
  errors.value = {}
  show.value = true
}

async function submit() {
  if (saving.value) return
  const e: Record<string, string> = {}
  if (!form.value.server_id) e.server_id = t('common.required')
  if (!form.value.node_id) e.node_id = t('common.required')
  errors.value = e
  if (Object.keys(e).length) return
  saving.value = true
  try {
    await ucApi.createForwardRule({
      name: form.value.name.trim(),
      server_id: form.value.server_id!,
      node_id: form.value.node_id!,
      protocol: form.value.protocol,
    })
    feedback.success(t('uc.self.forward.created'))
    show.value = false
    await Promise.all([rules.run(), ua.loadSelfPermissions()])
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
  } finally {
    saving.value = false
  }
}

async function remove(r: UserForwardRule) {
  const ok = await confirmDialog({ content: t('uc.self.deleteConfirm', { name: r.name }), danger: true })
  if (!ok) return
  try {
    await ucApi.deleteForwardRule(r.id)
    feedback.success(t('uc.self.deleted'))
    await Promise.all([rules.run(), ua.loadSelfPermissions()])
  } catch (err) {
    reportError(err)
  }
}

/** host:port to connect to (IPv6 hosts in brackets). */
function connectAddr(r: UserForwardRule): string {
  if (!r.listen_port) return '—'
  const host = r.connect_host || r.listen_addr
  if (!host) return `:${r.listen_port}`
  return host.includes(':') ? `[${host}]:${r.listen_port}` : `${host}:${r.listen_port}`
}

const columns = computed<DataTableColumns<UserForwardRule>>(() => [
  { key: 'name', title: t('uc.self.forward.name'), width: 160, ellipsis: { tooltip: true }, render: (r) => h('span', { class: 'font-medium' }, r.name) },
  { key: 'server', title: t('uc.self.forward.server'), width: 140, ellipsis: { tooltip: true }, render: (r) => r.server_name || '—' },
  { key: 'listen', title: t('uc.self.forward.listen'), width: 200, render: (r) => h('span', { class: 'mono' }, connectAddr(r)) },
  { key: 'protocol', title: t('uc.self.forward.protocol'), width: 100, render: (r) => enumLabel(r.protocol) },
  {
    key: 'target',
    title: t('uc.self.forward.target'),
    minWidth: 160,
    ellipsis: { tooltip: true },
    render: (r) => (r.targets ?? []).map((x) => (x.node_id ? nodeName(x.node_id) : `${x.address}:${x.port}`)).join(', ') || '—',
  },
  { key: 'enabled', title: t('fields.enabled'), width: 100, render: (r) => h(StatusTag, { value: r.enabled ? 'active' : 'disabled' }) },
  { key: 'created_at', title: t('common.createdAt'), width: 130, render: (r) => h(TimeText, { value: r.created_at }) },
  {
    key: 'actions',
    title: '',
    width: 80,
    render: (r) => h(NButton, { size: 'tiny', quaternary: true, type: 'error', onClick: () => remove(r) }, () => t('common.delete')),
  },
])
</script>

<template>
  <div>
    <PageHeader :title="t('uc.self.forward.title')" />
    <SelfServiceGate
      v-slot="{ full }"
      :granted="(p) => p.self_forward_quota > 0"
      :used="(p) => p.used_forwards"
      :total="(p) => p.self_forward_quota"
    >
      <div class="flex justify-end">
        <NButton type="primary" :disabled="full" @click="openCreate">
          <template #icon><Plus :size="16" /></template>
          {{ t('uc.self.forward.create') }}
        </NButton>
      </div>
      <div class="m-panel overflow-hidden">
        <AsyncState
          :loading="rules.loading.value && !rules.data.value"
          :error="rules.error.value"
          :empty="!!rules.data.value && !rules.data.value.length"
          :empty-title="t('uc.self.forward.empty')"
          empty-hint=""
          path="/api/v1/user/forward-rules"
          compact
          @retry="rules.run"
        >
          <NDataTable
            size="small"
            :bordered="false"
            :class="{ 'm-no-thead': isMobile }"
            :columns="isMobile ? stackColumns(columns) : columns"
            :data="rules.data.value ?? []"
            :row-key="(r: UserForwardRule) => r.id"
            :scroll-x="isMobile ? undefined : 1040"
            table-layout="fixed"
          />
        </AsyncState>
      </div>
    </SelfServiceGate>

    <NModal v-model:show="show" preset="card" :title="t('uc.self.forward.create')" style="width: min(480px, calc(100vw - 32px))">
      <NForm label-placement="top" @submit.prevent="submit">
        <NFormItem :label="t('uc.self.forward.name')">
          <NInput v-model:value="form.name" />
        </NFormItem>
        <NFormItem required :validation-status="errors.server_id ? 'error' : undefined" :feedback="errors.server_id">
          <template #label><FieldLabel :text="t('uc.self.forward.server')" :help="t('uc.self.forward.serverHint')" /></template>
          <NSelect
            v-model:value="form.server_id"
            filterable
            :loading="servers.loading.value"
            :options="serverOptions"
            :placeholder="servers.data.value && !servers.data.value.length ? t('uc.self.forward.noServers') : undefined"
          />
        </NFormItem>
        <NFormItem
          :label="t('uc.self.forward.node')"
          required
          :validation-status="errors.node_id ? 'error' : undefined"
          :feedback="errors.node_id"
        >
          <NSelect
            v-model:value="form.node_id"
            filterable
            :loading="nodes.loading.value"
            :options="(nodes.data.value ?? []).map((n) => ({ label: `${n.name} · ${protocolName(n.protocol)}`, value: n.id }))"
          />
        </NFormItem>
        <NFormItem :label="t('uc.self.forward.protocol')">
          <NSelect v-model:value="form.protocol" :options="['tcp', 'udp', 'both'].map((p) => ({ label: enumLabel(p), value: p }))" />
        </NFormItem>
        <div class="flex justify-end gap-2">
          <NButton @click="show = false">{{ t('common.cancel') }}</NButton>
          <NButton type="primary" attr-type="submit" :loading="saving">{{ t('common.create') }}</NButton>
        </div>
      </NForm>
    </NModal>
  </div>
</template>
