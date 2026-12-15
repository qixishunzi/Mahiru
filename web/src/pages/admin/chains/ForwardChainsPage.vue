<script setup lang="ts">
import { computed, h, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NModal } from 'naive-ui'
import { History, Rocket, ShieldCheck, Workflow } from '@lucide/vue'
import type { ChainGraph, ChainIssue, Deployment, ForwardChain, ResourceRow } from '@/api/types'
import { chainApi } from '@/api/chains'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import StatusTag from '@/components/common/StatusTag.vue'
import ChainCreateDialog from '@/components/chains/ChainCreateDialog.vue'
import ChainIssueList from '@/components/chains/ChainIssueList.vue'
import ChainDeploymentCard from '@/components/chains/ChainDeploymentCard.vue'
import { graphStats } from '@/components/chains/chainModel'

const { t } = useI18n()
const router = useRouter()

const page = ref<InstanceType<typeof ResourcePage> | null>(null)
const createShow = ref(false)
const validateShow = ref(false)
const validateResult = shallowRef<{ name: string; ok: boolean; issues: ChainIssue[] } | null>(null)
const deployShow = ref(false)
const deployment = shallowRef<Deployment | null>(null)

const asChain = (row: ResourceRow) => row as unknown as ForwardChain

function openEditor(row: ResourceRow, query?: Record<string, string>) {
  void router.push({ name: 'chain-editor', params: { id: row.id }, query })
}

async function validate(row: ResourceRow) {
  try {
    const res = await chainApi.validate(row.id)
    validateResult.value = { name: asChain(row).name, ok: res.ok, issues: res.issues ?? [] }
    validateShow.value = true
    void page.value?.reload()
  } catch (e) {
    reportError(e)
  }
}

async function deploy(row: ResourceRow) {
  const c = asChain(row)
  const ok = await confirmDialog({
    title: t('chain.deploy.confirmTitle'),
    content: t('chain.list.deployConfirm', { name: c.name, v: c.version }),
    positiveText: t('chain.editor.deploy'),
  })
  if (!ok) return
  try {
    deployment.value = await chainApi.deploy(row.id)
    deployShow.value = true
    feedback.success(t('chain.list.deployStarted'))
    void page.value?.reload()
  } catch (e) {
    reportError(e)
  }
}

function layers(row: ResourceRow) {
  const s = graphStats(row.graph as ChainGraph | null)
  return h('span', { class: 'text-[12.5px] text-ink-2 whitespace-nowrap' }, t('chain.list.layerCounts', { entry: s.entry, relay: s.relay, exit: s.exit }))
}

function versionCell(row: ResourceRow) {
  const c = asChain(row)
  const pending = c.deployed_version > 0 && c.version > c.deployed_version
  return h('div', { class: 'num flex flex-col gap-0.5 leading-snug' }, [
    h('div', t('chain.list.versionCell', { v: c.version })),
    h(
      'div',
      { class: `text-[11.5px] ${pending ? 'text-warn' : 'text-ink-3'}` },
      c.deployed_version ? (pending ? t('chain.list.pendingDeploy') : t('chain.list.deployedCell', { v: c.deployed_version })) : t('chain.list.notDeployed'),
    ),
  ])
}

const overrides = computed<ResourceOverrides>(() => ({
  columnOrder: ['name', 'status', 'version', 'entry_domain', 'last_error'],
  columns: {
    status: { width: 120, render: (row) => h(StatusTag, { value: String(row.status ?? '') }) },
    version: { title: t('common.version'), width: 140, render: versionCell },
    entry_domain: { width: 150 },
    last_error: {
      width: 220,
      render: (row) =>
        row.last_error
          ? h('span', { class: 'block max-w-[210px] truncate text-[12.5px] text-bad', title: String(row.last_error) }, String(row.last_error))
          : h('span', { class: 'text-ink-3' }, '—'),
    },
  },
  extraColumns: [{ key: 'layers', title: t('chain.list.layers'), width: 190, after: 'name', render: layers }],
  rowLink: (row) => ({ name: 'chain-editor', params: { id: row.id } }),
  create: () => {
    createShow.value = true
  },
  form: { mode: { hidden: true } },
  rowActions: [
    { key: 'editor', label: t('chain.list.openEditor'), icon: Workflow, handler: (row) => openEditor(row) },
    { key: 'validate', label: t('chain.list.validate'), icon: ShieldCheck, handler: validate },
    { key: 'deploy', label: t('chain.list.deploy'), icon: Rocket, perm: 'chains:write', handler: deploy },
    { key: 'versions', label: t('chain.list.versions'), icon: History, handler: (row) => openEditor(row, { panel: 'versions' }) },
  ],
}))

function onCreated(c: ForwardChain) {
  void router.push({ name: 'chain-editor', params: { id: c.id } })
}
</script>

<template>
  <div>
    <ResourcePage
      ref="page"
      resource="forward-chains"
      :title="t('nav.items.forwardChains')"
      :fixed-query="{ mode: 'port_forward' }"
      :overrides="overrides"
    />
    <ChainCreateDialog v-model:show="createShow" @created="onCreated" />
    <NModal
      v-model:show="validateShow"
      preset="card"
      :title="validateResult ? `${t('chain.list.validate')} · ${validateResult.name}` : t('chain.list.validate')"
      style="width: min(560px, calc(100vw - 32px))"
    >
      <div v-if="validateResult">
        <div class="mb-3 text-[13px]" :class="validateResult.ok ? 'text-ok' : 'text-bad'">
          {{ validateResult.ok ? t('chain.list.validateOk') : t('chain.list.validateIssues', { n: validateResult.issues.length }) }}
        </div>
        <ChainIssueList v-if="validateResult.issues.length" :issues="validateResult.issues" />
      </div>
    </NModal>
    <NModal v-model:show="deployShow" preset="card" :title="t('chain.deploy.title')" style="width: min(560px, calc(100vw - 32px))">
      <ChainDeploymentCard :deployment="deployment" />
    </NModal>
  </div>
</template>
