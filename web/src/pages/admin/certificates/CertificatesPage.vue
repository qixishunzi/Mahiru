<script setup lang="ts">
import { computed, h, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { FileUp, FileText, Globe, KeyRound, RefreshCw, Send, ShieldX, Stamp } from '@lucide/vue'
import type { Certificate, ResourceRow } from '@/api/types'
import { configApi, summarizeResult, type ActionResult } from '@/api/config'
import { confirmDialog, feedback } from '@/services/feedback'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { ResourceOverrides, ResourcePageContext } from '@/components/resource/types'
import ExpiryText from '@/components/config/ExpiryText.vue'
import CertificateImportModal from '@/components/config/CertificateImportModal.vue'
import CertificateRequestModal from '@/components/config/CertificateRequestModal.vue'
import CertificateSelfSignedModal from '@/components/config/CertificateSelfSignedModal.vue'
import CertificateDetailDrawer from '@/components/config/CertificateDetailDrawer.vue'
import PanelProxyDialog from '@/components/config/PanelProxyDialog.vue'

const { t } = useI18n()

const page = ref<InstanceType<typeof ResourcePage> | null>(null)
const importShow = ref(false)
const requestShow = ref(false)
const selfSignedShow = ref(false)
const detailShow = ref(false)
const proxyShow = ref(false)
const detail = shallowRef<Certificate | null>(null)

const asCert = (row: ResourceRow) => row as unknown as Certificate

function openDetail(row: ResourceRow) {
  detail.value = asCert(row)
  detailShow.value = true
}

async function run(fn: () => Promise<ActionResult>, ok: string, ctx: ResourcePageContext) {
  const r = await fn()
  const s = summarizeResult(r)
  feedback.success(s ? `${ok} · ${s}` : ok)
  await ctx.reload()
}

const overrides = computed<ResourceOverrides>(() => ({
  create: () => {
    requestShow.value = true
  },
  toolbarActions: [
    // certificates are requested or imported through their own dialogs (not the generic form)
    {
      key: 'request',
      label: t('cert.request'),
      icon: Stamp,
      primary: true,
      perm: 'certificates:write',
      handler: () => {
        requestShow.value = true
      },
    },
    {
      key: 'import',
      label: t('cert.import'),
      icon: FileUp,
      perm: 'certificates:write',
      handler: () => {
        importShow.value = true
      },
    },
    {
      key: 'self-signed',
      label: t('cert.selfSigned'),
      icon: KeyRound,
      perm: 'certificates:write',
      handler: () => {
        selfSignedShow.value = true
      },
    },
    {
      key: 'panel-proxy',
      label: t('panelProxy.button'),
      icon: Globe,
      perm: 'settings:write',
      handler: () => {
        proxyShow.value = true
      },
    },
  ],
  // issuer stays in the details view; it crowded the table
  columnOrder: ['name', 'domains', 'source', 'not_after', 'status', 'auto_renew'],
  columns: {
    name: {
      minWidth: 155,
      render: (row: ResourceRow) => {
        const name = String(row.name || '')
        return h('div', { class: 'flex min-w-0 flex-col' }, [
          h(
            'a',
            {
              href: '#',
              class: 'm-link truncate font-medium',
              title: name,
              onClick: (e: MouseEvent) => {
                e.preventDefault()
                openDetail(row)
              },
            },
            name,
          ),
        ])
      },
    },
    domains: { minWidth: 155 },
    source: { width: 92 },
    not_after: {
      width: 148,
      render: (row: ResourceRow) =>
        h(ExpiryText, { at: (row.not_after as string | null) ?? null, warnDays: Number(row.renew_before_days) || 30 }),
    },
    status: { width: 102 },
    auto_renew: { width: 88 },
    last_error: {
      render: (row: ResourceRow) =>
        row.last_error
          ? h('span', { class: 'block max-w-[220px] truncate text-[12px] text-bad', title: String(row.last_error) }, String(row.last_error))
          : h('span', { class: 'text-ink-3' }, '—'),
    },
    version: { render: (row: ResourceRow) => h('span', { class: 'num' }, `v${Number(row.version) || 0}`) },
  },
  form: {
    source: { hidden: true },
    challenge_type: {
      hidden: ({ row }) => row?.source !== 'acme',
      options: [
        { label: 'DNS-01', value: 'dns01' },
        { label: 'HTTP-01', value: 'http01' },
      ],
    },
    dns_provider_id: { hidden: ({ model, row }) => row?.source !== 'acme' || model.challenge_type !== 'dns01' },
    acme_email: { hidden: ({ row }) => row?.source !== 'acme' },
    ca_url: { hidden: ({ row }) => row?.source !== 'acme' },
    renew_before_days: { help: t('cert.renewBeforeHint') },
  },
  rowActions: [
    { key: 'details', label: t('cert.details'), icon: FileText, handler: (row: ResourceRow) => openDetail(row) },
    {
      key: 'issue',
      label: t('cert.issue'),
      icon: Stamp,
      perm: 'certificates:write',
      show: (row: ResourceRow) => row.source === 'acme' && ['pending', 'failed', ''].includes(String(row.status ?? '')),
      handler: (row: ResourceRow, ctx) => run(() => configApi.issueCertificate(row.id), t('cert.issued'), ctx),
    },
    {
      key: 'renew',
      label: t('cert.renew'),
      icon: RefreshCw,
      perm: 'certificates:write',
      show: (row: ResourceRow) => row.source === 'acme' && !!row.cert_pem && row.status !== 'revoked',
      handler: (row: ResourceRow, ctx) => run(() => configApi.renewCertificate(row.id), t('cert.renewed'), ctx),
    },
    {
      key: 'deploy',
      label: t('cert.deploy'),
      icon: Send,
      perm: 'certificates:write',
      show: (row: ResourceRow) => !!row.cert_pem && row.status !== 'revoked',
      handler: (row: ResourceRow, ctx) => run(() => configApi.deployCertificate(row.id), t('cert.deployed'), ctx),
    },
    {
      key: 'revoke',
      label: t('cert.revoke'),
      icon: ShieldX,
      danger: true,
      perm: 'certificates:write',
      show: (row: ResourceRow) => row.source === 'acme' && !!row.cert_pem && row.status !== 'revoked',
      handler: async (row: ResourceRow, ctx) => {
        const ok = await confirmDialog({ content: t('cert.revokeConfirm', { name: String(row.name || row.id) }), danger: true })
        if (ok) await run(() => configApi.revokeCertificate(row.id), t('cert.revoked'), ctx)
      },
    },
  ],
}))

function onCreated() {
  void page.value?.reload()
}
</script>

<template>
  <div>
    <ResourcePage ref="page" resource="certificates" :title="t('cert.title')" :overrides="overrides" />
    <CertificateImportModal v-model:show="importShow" @done="onCreated" />
    <CertificateRequestModal v-model:show="requestShow" @done="onCreated" />
    <CertificateSelfSignedModal v-model:show="selfSignedShow" @done="onCreated" />
    <CertificateDetailDrawer v-model:show="detailShow" :cert="detail" />
    <PanelProxyDialog v-model:show="proxyShow" />
  </div>
</template>
