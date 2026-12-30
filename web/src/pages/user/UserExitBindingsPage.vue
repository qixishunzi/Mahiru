<script setup lang="ts">
import { protocolName } from '@/components/network/display'
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  NAlert,
  NButton,
  NDataTable,
  NForm,
  NFormItem,
  NInput,
  NModal,
  NRadioButton,
  NRadioGroup,
  NSelect,
  NTag,
  type DataTableColumns,
} from 'naive-ui'
import { Plus } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import { isApiError } from '@/api/client'
import type { RouteMatch, UserExitBinding } from '@/api/types'
import { useAsync } from '@/composables/useAsync'
import { useUserAuthStore } from '@/stores/userAuth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TagsInput from '@/components/resource/TagsInput.vue'
import SelfServiceGate from '@/components/user/SelfServiceGate.vue'
import { stackColumns } from '@/utils/stackColumns'
import { useBreakpoint } from '@/composables/useBreakpoint'

const { t } = useI18n()
const { isMobile } = useBreakpoint()
const ua = useUserAuthStore()
const exits = useAsync((s) => ucApi.exitBindings(s))
const externals = useAsync((s) => ucApi.externalNodes(s))

const show = ref(false)
const saving = ref(false)
const form = ref({
  name: '',
  external_node_id: null as string | null,
  scope: 'all' as 'all' | 'match',
  domain_suffix: [] as string[],
  domain_keyword: [] as string[],
  ip_cidr: [] as string[],
})
const errors = ref<Record<string, string>>({})

function openCreate() {
  form.value = { name: '', external_node_id: null, scope: 'all', domain_suffix: [], domain_keyword: [], ip_cidr: [] }
  errors.value = {}
  show.value = true
}

async function submit() {
  if (saving.value) return
  const e: Record<string, string> = {}
  if (!form.value.external_node_id) e.external_node_id = t('common.required')
  errors.value = e
  if (Object.keys(e).length) return
  const match: RouteMatch = {}
  if (form.value.scope === 'match') {
    if (form.value.domain_suffix.length) match.domain_suffix = form.value.domain_suffix
    if (form.value.domain_keyword.length) match.domain_keyword = form.value.domain_keyword
    if (form.value.ip_cidr.length) match.ip_cidr = form.value.ip_cidr
  }
  saving.value = true
  try {
    await ucApi.createExitBinding({
      name: form.value.name.trim(),
      external_node_id: form.value.external_node_id!,
      scope: form.value.scope,
      match,
    })
    feedback.success(t('uc.self.exits.created'))
    show.value = false
    await Promise.all([exits.run(), ua.loadSelfPermissions()])
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
  } finally {
    saving.value = false
  }
}

async function remove(x: UserExitBinding) {
  const ok = await confirmDialog({ content: t('uc.self.deleteConfirm', { name: x.name }), danger: true })
  if (!ok) return
  try {
    await ucApi.deleteExitBinding(x.id)
    feedback.success(t('uc.self.deleted'))
    await Promise.all([exits.run(), ua.loadSelfPermissions()])
  } catch (err) {
    reportError(err)
  }
}

function matchChips(m: RouteMatch | null | undefined) {
  const out: string[] = []
  for (const v of m?.domain_suffix ?? []) out.push(`*.${v}`)
  for (const v of m?.domain_keyword ?? []) out.push(`~${v}`)
  for (const v of m?.ip_cidr ?? []) out.push(v)
  return out
}

const columns = computed<DataTableColumns<UserExitBinding>>(() => [
  { key: 'name', title: t('uc.self.exits.name'), minWidth: 160, render: (x) => h('span', { class: 'font-medium' }, x.name) },
  {
    key: 'scope',
    title: t('uc.self.exits.scope'),
    minWidth: 220,
    render: (x) =>
      x.scope === 'all' || !matchChips(x.match).length
        ? t('uc.self.exits.scopeAll')
        : h(
            'span',
            { class: 'inline-flex flex-wrap gap-1' },
            matchChips(x.match).map((c) => h(NTag, { size: 'small', bordered: false }, () => c)),
          ),
  },
  { key: 'priority', title: t('uc.self.exits.priority'), width: 90, render: (x) => h('span', { class: 'num' }, String(x.priority)) },
  { key: 'enabled', title: t('fields.enabled'), width: 100, render: (x) => h(StatusTag, { value: x.enabled ? 'active' : 'disabled' }) },
  {
    key: 'actions',
    title: '',
    width: 80,
    render: (x) =>
      x.created_by_user
        ? h(NButton, { size: 'tiny', quaternary: true, type: 'error', onClick: () => remove(x) }, () => t('common.delete'))
        : null,
  },
])
</script>

<template>
  <div>
    <PageHeader :title="t('uc.self.exits.title')" />
    <SelfServiceGate
      v-slot="{ full }"
      :granted="(p) => p.dedicated_exit && p.self_route_node_quota > 0"
      :used="(p) => p.used_exits"
      :total="(p) => p.self_route_node_quota"
    >
      <div class="flex justify-end">
        <NButton type="primary" :disabled="full" @click="openCreate">
          <template #icon><Plus :size="16" /></template>
          {{ t('uc.self.exits.create') }}
        </NButton>
      </div>
      <div class="m-panel overflow-hidden">
        <AsyncState
          :loading="exits.loading.value && !exits.data.value"
          :error="exits.error.value"
          :empty="!!exits.data.value && !exits.data.value.length"
          :empty-title="t('uc.self.exits.empty')"
          empty-hint=""
          path="/api/v1/user/exit-bindings"
          compact
          @retry="exits.run"
        >
          <NDataTable
            size="small"
            :bordered="false"
            :class="{ 'm-no-thead': isMobile }"
            :columns="isMobile ? stackColumns(columns) : columns"
            :data="exits.data.value ?? []"
            :row-key="(x: UserExitBinding) => x.id"
            :scroll-x="isMobile ? undefined : 680"
            table-layout="fixed"
          />
        </AsyncState>
      </div>
    </SelfServiceGate>

    <NModal v-model:show="show" preset="card" :title="t('uc.self.exits.create')" style="width: min(520px, calc(100vw - 32px))">
      <NForm label-placement="top" @submit.prevent="submit">
        <NFormItem :label="t('uc.self.exits.name')">
          <NInput v-model:value="form.name" />
        </NFormItem>
        <NFormItem required :validation-status="errors.external_node_id ? 'error' : undefined" :feedback="errors.external_node_id">
          <template #label
            ><FieldLabel
              :text="t('uc.self.exits.external')"
              :help="
                externals.data.value && !externals.data.value.length ? t('uc.self.exits.noExternal') : t('uc.self.exits.externalHint')
              "
          /></template>
          <NSelect
            v-model:value="form.external_node_id"
            filterable
            :loading="externals.loading.value"
            :options="(externals.data.value ?? []).map((n) => ({ label: `${n.name} · ${protocolName(n.protocol)}`, value: n.id, disabled: n.missing }))"
          />
        </NFormItem>
        <NFormItem :label="t('uc.self.exits.scope')">
          <NRadioGroup v-model:value="form.scope">
            <NRadioButton value="all">{{ t('uc.self.exits.scopeAll') }}</NRadioButton>
            <NRadioButton value="match">{{ t('uc.self.exits.scopeMatch') }}</NRadioButton>
          </NRadioGroup>
        </NFormItem>
        <template v-if="form.scope === 'match'">
          <NFormItem :label="t('uc.self.exits.domainSuffix')">
            <TagsInput v-model="form.domain_suffix" />
          </NFormItem>
          <NFormItem :label="t('uc.self.exits.domainKeyword')">
            <TagsInput v-model="form.domain_keyword" />
          </NFormItem>
          <NFormItem :label="t('uc.self.exits.ipCidr')">
            <TagsInput v-model="form.ip_cidr" cidr />
          </NFormItem>
        </template>
        <NAlert v-if="errors.match" type="error" :show-icon="false" class="mb-3">{{ errors.match }}</NAlert>
        <div class="flex justify-end gap-2">
          <NButton @click="show = false">{{ t('common.cancel') }}</NButton>
          <NButton type="primary" attr-type="submit" :loading="saving">{{ t('common.create') }}</NButton>
        </div>
      </NForm>
    </NModal>
  </div>
</template>
