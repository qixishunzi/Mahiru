<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, NInput, NModal, type DataTableColumns } from 'naive-ui'
import { Import } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import type { ExternalNode } from '@/api/types'
import { useAsync } from '@/composables/useAsync'
import { useUserAuthStore } from '@/stores/userAuth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { formatLatency } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import SelfServiceGate from '@/components/user/SelfServiceGate.vue'
import { flagEmoji } from '@/components/user/clientLinks'
import { protocolName } from '@/components/network/display'
import { stackColumns } from '@/utils/stackColumns'
import { useBreakpoint } from '@/composables/useBreakpoint'

const { t } = useI18n()
const { isMobile } = useBreakpoint()
const ua = useUserAuthStore()
const list = useAsync((s) => ucApi.externalNodes(s))

const show = ref(false)
const text = ref('')
const importing = ref(false)

async function submit() {
  if (importing.value || !text.value.trim()) return
  importing.value = true
  try {
    const r = await ucApi.importExternalNodes(text.value)
    const added = r?.created ?? 0
    const skipped = r?.skipped ?? 0
    feedback.success(
      skipped > 0
        ? t('uc.external.importedWithSkip', { added, skipped })
        : t('uc.self.external.imported', { n: added }),
    )
    show.value = false
    text.value = ''
    await Promise.all([list.run(), ua.loadSelfPermissions()])
  } catch (e) {
    reportError(e)
  } finally {
    importing.value = false
  }
}

async function remove(n: ExternalNode) {
  const ok = await confirmDialog({ content: t('uc.self.deleteConfirm', { name: n.name }), danger: true })
  if (!ok) return
  try {
    await ucApi.deleteExternalNode(n.id)
    feedback.success(t('uc.self.deleted'))
    await Promise.all([list.run(), ua.loadSelfPermissions()])
  } catch (e) {
    reportError(e)
  }
}

const columns = computed<DataTableColumns<ExternalNode>>(() => [
  {
    key: 'name',
    title: t('fields.name'),
    minWidth: 180,
    render: (n) =>
      h('span', { class: 'inline-flex items-center gap-2' }, [
        flagEmoji(n.country_code) ? h('span', { 'aria-hidden': 'true' }, flagEmoji(n.country_code)) : null,
        h('span', { class: 'font-medium' }, n.name),
      ]),
  },
  { key: 'protocol', title: t('uc.self.external.protocol'), width: 120, render: (n) => h('span', protocolName(n.protocol) || n.protocol) },
  { key: 'server', title: t('uc.self.external.server'), minWidth: 180, render: (n) => h('span', { class: 'mono' }, `${n.server}:${n.port}`) },
  { key: 'latency', title: t('uc.nodes.latency'), width: 100, render: (n) => h('span', { class: 'num' }, n.latency_ms ? formatLatency(n.latency_ms) : '—') },
  {
    key: 'status',
    title: t('common.status'),
    width: 110,
    render: (n) =>
      n.missing
        ? h(StatusTag, { value: 'expired', label: t('uc.self.external.missing') })
        : h(StatusTag, { value: n.enabled ? 'active' : 'disabled' }),
  },
  {
    key: 'actions',
    title: '',
    width: 80,
    render: (n) => h(NButton, { size: 'tiny', quaternary: true, type: 'error', onClick: () => remove(n) }, () => t('common.delete')),
  },
])
</script>

<template>
  <div>
    <PageHeader :title="t('uc.self.external.title')" />
    <SelfServiceGate
      v-slot="{ full }"
      :granted="(p) => p.external_import_quota > 0"
      :used="(p) => p.used_external"
      :total="(p) => p.external_import_quota"
    >
      <div class="flex justify-end">
        <NButton type="primary" :disabled="full" @click="show = true">
          <template #icon><Import :size="16" /></template>
          {{ t('uc.self.external.import') }}
        </NButton>
      </div>
      <div class="m-panel overflow-hidden">
        <AsyncState
          :loading="list.loading.value && !list.data.value"
          :error="list.error.value"
          :empty="!!list.data.value && !list.data.value.length"
          :empty-title="t('uc.self.external.empty')"
          empty-hint=""
          path="/api/v1/user/external-nodes"
          compact
          @retry="list.run"
        >
          <NDataTable size="small" :bordered="false" :class="{ 'm-no-thead': isMobile }" :columns="isMobile ? stackColumns(columns) : columns" :data="list.data.value ?? []" :row-key="(n: ExternalNode) => n.id" :scroll-x="isMobile ? undefined : 760" table-layout="fixed" />
        </AsyncState>
      </div>
    </SelfServiceGate>

    <NModal v-model:show="show" preset="card" :title="t('uc.self.external.import')" style="width: min(600px, calc(100vw - 32px))">
      <div class="mb-1.5 text-[13px] text-ink-2">{{ t('uc.self.external.importLabel') }}</div>
      <NInput
        v-model:value="text"
        type="textarea"
        :rows="10"
        class="mono"
        :placeholder="t('uc.self.external.importPlaceholder')"
        :input-props="{ spellcheck: false }"
      />
      <div class="mt-4 flex justify-end gap-2">
        <NButton @click="show = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="importing" :disabled="!text.trim()" @click="submit">{{ t('common.import') }}</NButton>
      </div>
    </NModal>
  </div>
</template>
