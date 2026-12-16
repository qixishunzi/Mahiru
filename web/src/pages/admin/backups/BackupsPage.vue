<script setup lang="ts">
import { computed, h, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  NAlert,
  NButton,
  NCheckbox,
  NDataTable,
  NInput,
  NModal,
  NRadio,
  NRadioGroup,
  NSpin,
  NStep,
  NSteps,
  type DataTableColumns,
} from 'naive-ui'
import { CloudDownload, DatabaseBackup, Download, Lock, RotateCcw, Trash2, Upload } from '@lucide/vue'
import type { BackupRecord } from '@/api/types'
import { systemApi, type RemoteBackupSource, type RestoreResult } from '@/api/system'
import { useAsync, usePolling } from '@/composables/useAsync'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { useAuthStore } from '@/stores/auth'
import { feedback, getDialog, reportError } from '@/services/feedback'
import { downloadResponse } from '@/utils/browser'
import { enumLabel } from '@/utils/labels'
import { formatBytes, formatDateTime } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import CopyText from '@/components/common/CopyText.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import RefLink from '@/components/common/RefLink.vue'
import BackupSettingsForm from '@/components/system/BackupSettingsForm.vue'

const { t } = useI18n()
const auth = useAuthStore()
const { isMobile } = useBreakpoint()

const page = ref(1)
const pageSize = ref(20)
const list = useAsync((signal) => systemApi.backups({ page: page.value, page_size: pageSize.value }, signal), { keepData: true })
usePolling(() => void list.reload(), 30000)
const rows = computed(() => list.data.value?.items ?? [])

// --- create -----------------------------------------------------------------
const createShow = ref(false)
const createKind = ref<'full' | 'config'>('full')
const creating = ref(false)

async function create() {
  creating.value = true
  try {
    await systemApi.createBackup({ kind: createKind.value })
    feedback.success(t('bak.created'))
    createShow.value = false
    page.value = 1
    await list.reload()
  } catch (e) {
    reportError(e)
  } finally {
    creating.value = false
  }
}

const storageText = (s: string) =>
  (s || '')
    .split(',')
    .filter(Boolean)
    .map((x) => enumLabel(x))
    .join(' · ') || '—'

// --- upload -----------------------------------------------------------------
const fileInput = ref<HTMLInputElement | null>(null)
const uploading = ref(false)

async function onFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  uploading.value = true
  try {
    await systemApi.uploadBackup(file)
    feedback.success(t('bak.uploaded'))
    page.value = 1
    await list.reload()
  } catch (e) {
    reportError(e)
  } finally {
    uploading.value = false
  }
}

// --- import from the cloud ----------------------------------------------------
const cloudShow = ref(false)
const cloudLoading = ref(false)
const cloudSources = ref<RemoteBackupSource[] | null>(null)
const importing = ref<string | null>(null)

async function openCloud() {
  cloudShow.value = true
  cloudSources.value = null
  cloudLoading.value = true
  try {
    cloudSources.value = await systemApi.remoteBackups()
  } catch (e) {
    reportError(e)
  } finally {
    cloudLoading.value = false
  }
}

async function importCloud(target: string, name: string) {
  importing.value = `${target}/${name}`
  try {
    await systemApi.importRemoteBackup(target, name)
    feedback.success(t('bak.imported'))
    cloudShow.value = false
    page.value = 1
    await list.reload()
  } catch (e) {
    reportError(e)
  } finally {
    importing.value = null
  }
}

// --- download ---------------------------------------------------------------
const downloading = ref<string | null>(null)

async function download(b: BackupRecord) {
  downloading.value = b.id
  try {
    const res = await systemApi.downloadBackup(b.id)
    await downloadResponse(res, `mahiru-backup-${b.id}.bak`)
  } catch (e) {
    reportError(e)
  } finally {
    downloading.value = null
  }
}

// --- delete -----------------------------------------------------------------
const CLOUD_DELETABLE = new Set(['s3', 'r2', 'webdav', 'gdrive'])
const deleting = ref<string | null>(null)

function backupLabel(b: BackupRecord): string {
  const file = b.path?.split(/[\\/]/).pop()
  return file || formatDateTime(b.created_at)
}

function removeBackup(b: BackupRecord) {
  const dialog = getDialog()
  const name = backupLabel(b)
  const cloudTargets = b.path
    ? (b.storage || '')
        .split(',')
        .map((x) => x.trim())
        .filter((x) => CLOUD_DELETABLE.has(x))
    : []
  const alsoRemote = ref(false)
  const prompt = b.path ? t('bak.deleteConfirm', { name }) : t('bak.deleteFailedConfirm', { name })

  const runDelete = async (remote: boolean): Promise<boolean> => {
    deleting.value = b.id
    try {
      await systemApi.deleteBackup(b.id, remote)
      feedback.success(t('bak.deleted'))
      if (rows.value.length <= 1 && page.value > 1) {
        page.value -= 1
      }
      await list.reload()
      return true
    } catch (e) {
      reportError(e)
      return false
    } finally {
      deleting.value = null
    }
  }

  if (!dialog) {
    if (window.confirm(prompt)) void runDelete(false)
    return
  }
  const d = dialog.error({
    title: t('bak.deleteTitle'),
    content: () =>
      cloudTargets.length
        ? h('div', { class: 'flex flex-col gap-2.5' }, [
            h('div', prompt),
            h(
              NCheckbox,
              {
                checked: alsoRemote.value,
                'onUpdate:checked': (v: boolean) => {
                  alsoRemote.value = v
                },
              },
              () => t('bak.deleteRemoteAlso', { targets: cloudTargets.map((x) => enumLabel(x)).join(' / ') }),
            ),
          ])
        : h('div', prompt),
    positiveText: t('common.delete'),
    negativeText: t('common.cancel'),
    closable: false,
    onPositiveClick: async () => {
      d.loading = true
      try {
        return await runDelete(alsoRemote.value)
      } finally {
        d.loading = false
      }
    },
  })
}

// --- restore (dry run first, then typed confirmation) -----------------------
const CONFIRM_WORD = 'RESTORE'
const restoreTarget = shallowRef<BackupRecord | null>(null)
const restoreShow = ref(false)
const dryRunning = ref(false)
const dryResult = ref<RestoreResult | undefined>(undefined)
const dryError = shallowRef<unknown>(null)
const confirmText = ref('')
const passphrase = ref('')
const restoring = ref(false)
const restoreResult = ref<RestoreResult | undefined>(undefined)
const restoreOutcome = ref<'done' | 'manual' | 'timeout'>('done')
const restoreEpoch = ref(0)

const restoreInstructions = computed(() => {
  const r = restoreResult.value
  if (!r || typeof r !== 'object') return ''
  if (typeof r.instructions === 'string' && r.instructions) return r.instructions
  if (typeof r.note === 'string' && r.note) return r.note
  return ''
})

function openRestore(b: BackupRecord) {
  restoreTarget.value = b
  dryResult.value = undefined
  dryError.value = null
  confirmText.value = ''
  passphrase.value = ''
  restoreResult.value = undefined
  restoreOutcome.value = 'done'
  restoreShow.value = true
}

async function runDry() {
  if (!restoreTarget.value) return
  dryRunning.value = true
  dryError.value = null
  try {
    dryResult.value = await systemApi.restoreBackup(restoreTarget.value.id, true, passphrase.value)
  } catch (e) {
    dryResult.value = undefined
    dryError.value = e
  } finally {
    dryRunning.value = false
  }
}

const restarting = ref(false)
async function waitForPanel(): Promise<boolean> {
  await new Promise((r) => setTimeout(r, 2500))
  const deadline = Date.now() + 120_000
  while (Date.now() < deadline) {
    try {
      const res = await fetch('/readyz', { cache: 'no-store' })
      if (res.ok) return true
    } catch {
      // still restarting
    }
    await new Promise((r) => setTimeout(r, 1500))
  }
  return false
}

async function runRestore() {
  if (!restoreTarget.value || confirmText.value !== CONFIRM_WORD) return
  restoring.value = true
  try {
    const r = await systemApi.restoreBackup(restoreTarget.value.id, false, passphrase.value)
    const isManual =
      !!r &&
      (r.restored === false || (!r.staged && !r.restart && (typeof r.instructions === 'string' || typeof r.note === 'string')))
    if (isManual) {
      restoreOutcome.value = 'manual'
      restoreResult.value = r
      feedback.info(t('bak.restoreManualTitle'))
      return
    }
    // the panel restarts to swap the database in: wait until it answers again
    restarting.value = true
    const healthy = await waitForPanel()
    restarting.value = false
    restoreResult.value = r
    if (!healthy) {
      restoreOutcome.value = 'timeout'
      feedback.warning(t('bak.restoreTimeout'))
      return
    }
    restoreOutcome.value = 'done'
    feedback.success(t('bak.restoreDone'))
    // the restored database may carry different sessions / permissions
    await auth.fetchMe(true).catch(() => null)
    await list.reload()
    restoreEpoch.value++
  } catch (e) {
    reportError(e)
  } finally {
    restoring.value = false
    restarting.value = false
  }
}

const dryOk = computed(() => dryResult.value !== undefined && !dryError.value && (dryResult.value as { ok?: unknown } | null)?.ok !== false)
const restoreStep = computed(() => (restoreResult.value !== undefined ? 3 : dryOk.value ? 2 : 1))
const canRestore = computed(() => auth.can('backups:restore'))
const canWrite = computed(() => auth.can('backups:write'))

// --- table --------------------------------------------------------------------
// phones: one stacked column (time and status; kind · size · storage; actions)
const mobileColumns = computed<DataTableColumns<BackupRecord>>(() => [
  {
    key: 'entry',
    title: t('fields.created_at'),
    render: (b) =>
      h('div', { class: 'flex min-w-0 flex-col gap-1.5 py-0.5' }, [
        h('div', { class: 'flex min-w-0 items-center gap-2' }, [
          h(TimeText, { value: b.created_at, mode: 'both', class: 'min-w-0 flex-1' }),
          h('span', { title: b.error || undefined, class: 'flex-none' }, [h(StatusTag, { value: b.status })]),
        ]),
        h('div', { class: 'flex flex-wrap items-center gap-x-3 text-[12.5px] text-ink-2' }, [
          h('span', enumLabel(b.kind) || '—'),
          h('span', { class: 'num' }, b.size ? formatBytes(b.size) : '—'),
          h('span', { class: 'inline-flex items-center gap-1' }, [
            storageText(b.storage),
            b.encrypted ? h(Lock, { size: 13, class: 'text-ink-3', 'aria-label': t('fields.encrypted') }) : null,
          ]),
        ]),
        b.status !== 'running' && (canWrite.value || (canRestore.value && b.status !== 'failed'))
          ? h('div', { class: 'flex gap-2' }, [
              canWrite.value && b.status !== 'failed'
                ? h(
                    NButton,
                    { size: 'small', secondary: true, class: 'flex-1', loading: downloading.value === b.id, onClick: () => download(b) },
                    { icon: () => h(Download, { size: 15 }), default: () => t('bak.download') },
                  )
                : null,
              canRestore.value && b.status !== 'failed'
                ? h(
                    NButton,
                    { size: 'small', secondary: true, type: 'warning', class: 'flex-1', onClick: () => openRestore(b) },
                    { icon: () => h(RotateCcw, { size: 15 }), default: () => t('bak.restore') },
                  )
                : null,
              canWrite.value
                ? h(
                    NButton,
                    {
                      size: 'small',
                      secondary: true,
                      type: 'error',
                      class: b.status === 'failed' ? 'flex-1' : undefined,
                      loading: deleting.value === b.id,
                      onClick: () => removeBackup(b),
                    },
                    { icon: () => h(Trash2, { size: 15 }), default: () => t('common.delete') },
                  )
                : null,
            ])
          : null,
      ]),
  },
])

const columns = computed<DataTableColumns<BackupRecord>>(() => [
  { key: 'created_at', title: t('fields.created_at'), width: 168, render: (b) => h(TimeText, { value: b.created_at, mode: 'both' }) },
  { key: 'kind', title: t('fields.kind'), width: 96, render: (b) => enumLabel(b.kind) || '—' },
  { key: 'status', title: t('fields.status'), width: 110, render: (b) => h('span', { title: b.error || undefined }, [h(StatusTag, { value: b.status })]) },
  { key: 'size', title: t('fields.size'), width: 90, render: (b) => h('span', { class: 'num' }, b.size ? formatBytes(b.size) : '—') },
  {
    key: 'storage',
    title: t('fields.storage'),
    width: 100,
    render: (b) =>
      h('span', { class: 'flex items-center gap-1.5' }, [
        h('span', null, storageText(b.storage)),
        b.encrypted ? h(Lock, { size: 13, class: 'text-ink-3', 'aria-label': t('fields.encrypted') }) : null,
      ]),
  },
  {
    key: 'sha256',
    title: 'SHA-256',
    minWidth: 150,
    render: (b) => (b.sha256 ? h(CopyText, { text: b.sha256, display: `${b.sha256.slice(0, 16)}…` }) : h('span', { class: 'text-ink-3' }, '—')),
  },
  { key: 'created_by', title: t('fields.created_by'), width: 110, render: (b) => h(RefLink, { resource: 'admins', id: b.created_by || null }) },
  {
    key: 'actions',
    title: '',
    width: 220,
    fixed: isMobile.value ? undefined : 'right',
    render: (b) =>
      h('div', { class: 'flex justify-end gap-1' }, [
        canWrite.value && b.status !== 'failed' && b.status !== 'running'
          ? h(
              NButton,
              { size: 'tiny', quaternary: true, loading: downloading.value === b.id, onClick: () => download(b) },
              { icon: () => h(Download, { size: 14 }), default: () => t('bak.download') },
            )
          : null,
        canRestore.value && b.status !== 'failed' && b.status !== 'running'
          ? h(
              NButton,
              { size: 'tiny', quaternary: true, type: 'warning', onClick: () => openRestore(b) },
              { icon: () => h(RotateCcw, { size: 14 }), default: () => t('bak.restore') },
            )
          : null,
        canWrite.value && b.status !== 'running'
          ? h(
              NButton,
              { size: 'tiny', quaternary: true, type: 'error', loading: deleting.value === b.id, onClick: () => removeBackup(b) },
              { icon: () => h(Trash2, { size: 14 }), default: () => t('common.delete') },
            )
          : null,
      ]),
  },
])

const pagination = computed(() => ({
  page: page.value,
  pageSize: pageSize.value,
  itemCount: list.data.value?.meta.total ?? 0,
  showSizePicker: true,
  pageSizes: [20, 50, 100],
  simple: isMobile.value,
}))

function onPage(p: number) {
  page.value = p
  void list.reload()
}

function onPageSize(s: number) {
  pageSize.value = s
  page.value = 1
  void list.reload()
}
</script>

<template>
  <div class="flex flex-col gap-5">
    <PageHeader :title="t('bak.title')">
      <NButton v-if="canWrite" @click="openCloud">
        <template #icon><CloudDownload :size="16" /></template>
        {{ t('bak.fromCloud') }}
      </NButton>
      <NButton v-if="canWrite" :loading="uploading" @click="fileInput?.click()">
        <template #icon><Upload :size="16" /></template>
        {{ t('bak.upload') }}
      </NButton>
      <NButton v-if="canWrite" type="primary" @click="createShow = true">
        <template #icon><DatabaseBackup :size="16" /></template>
        {{ t('bak.create') }}
      </NButton>
      <input ref="fileInput" type="file" class="hidden" @change="onFile" />
    </PageHeader>

    <section class="m-panel overflow-hidden">
      <div class="border-b border-line px-4 py-2.5">
        <h2 class="m-0 text-[14px] font-semibold">{{ t('bak.listTitle') }}</h2>
      </div>
      <AsyncState
        :loading="list.loading.value && !rows.length"
        :error="list.error.value"
        :empty="!list.loading.value && !list.error.value && !rows.length"
        path="/api/v1/admin/backups"
        @retry="list.run"
      >
        <NDataTable
          remote
          size="small"
          :bordered="false"
          :class="{ 'm-no-thead': isMobile }"
          :columns="isMobile ? mobileColumns : columns"
          :data="rows"
          :loading="list.loading.value"
          :row-key="(b: BackupRecord) => b.id"
          :pagination="pagination"
          :scroll-x="isMobile ? undefined : 1060"
          table-layout="fixed"
          @update:page="onPage"
          @update:page-size="onPageSize"
        />
      </AsyncState>
      <div v-if="!canRestore" class="border-t border-line px-4 py-2 text-[12px] text-ink-3">{{ t('bak.noRestorePerm') }}</div>
    </section>

    <section class="m-panel p-5">
      <h2 class="m-0 mb-4 text-[15px] font-semibold">{{ t('bak.settingsTitle') }}</h2>
      <BackupSettingsForm :key="restoreEpoch" />
    </section>

    <NModal v-model:show="createShow" preset="card" :title="t('bak.createTitle')" style="width: min(440px, calc(100vw - 32px))">
      <div class="flex flex-col gap-4">
        <NRadioGroup v-model:value="createKind" :name="'backup-kind'">
          <div class="flex flex-col gap-2">
            <div
              v-for="k in (['full', 'config'] as const)"
              :key="k"
              class="cursor-pointer rounded-md border px-3 py-2.5 transition-colors"
              :class="createKind === k ? 'border-brand bg-brand-softer' : 'border-line'"
              @click="createKind = k"
            >
              <NRadio :value="k">
                <span class="font-medium">{{ enumLabel(k) }}</span>
              </NRadio>
              <div class="mt-1 pl-6 text-[12px] leading-relaxed text-ink-3">
                {{ k === 'full' ? t('bak.kindFullHint') : t('bak.kindConfigHint') }}
              </div>
            </div>
          </div>
        </NRadioGroup>
        <div class="flex justify-end gap-2">
          <NButton :disabled="creating" @click="createShow = false">{{ t('common.cancel') }}</NButton>
          <NButton type="primary" :loading="creating" @click="create">{{ t('bak.create') }}</NButton>
        </div>
      </div>
    </NModal>

    <NModal v-model:show="cloudShow" preset="card" :title="t('bak.fromCloud')" style="width: min(640px, calc(100vw - 32px))">
      <div v-if="cloudLoading" class="flex justify-center py-8"><NSpin /></div>
      <div v-else-if="cloudSources && !cloudSources.length" class="py-6 text-center text-[13px] text-ink-3">{{ t('bak.noCloudTarget') }}</div>
      <div v-else-if="cloudSources" class="flex max-h-[60vh] flex-col gap-4 overflow-y-auto">
        <section v-for="s in cloudSources" :key="s.target">
          <div class="m-eyebrow mb-2">{{ enumLabel(s.target) }}</div>
          <div v-if="s.error" class="text-[12.5px] text-bad">{{ s.error }}</div>
          <div v-else-if="!s.files.length" class="text-[12.5px] text-ink-3">{{ t('bak.noCloudBackups') }}</div>
          <div v-else class="flex flex-col divide-y divide-line rounded-md border border-line">
            <div v-for="f in s.files" :key="f.name" class="flex items-center gap-3 px-3 py-2">
              <div class="min-w-0 flex-1">
                <div class="mono truncate text-[12.5px]">{{ f.name }}</div>
                <div class="text-[12px] text-ink-3">
                  <TimeText :value="f.modified" mode="absolute" /><span v-if="f.size"> · {{ formatBytes(f.size) }}</span>
                </div>
              </div>
              <NButton size="small" :loading="importing === `${s.target}/${f.name}`" :disabled="!!importing" @click="importCloud(s.target, f.name)">
                {{ t('bak.import') }}
              </NButton>
            </div>
          </div>
        </section>
      </div>
    </NModal>

    <NModal
      v-model:show="restoreShow"
      preset="card"
      :title="t('bak.restoreTitle')"
      :mask-closable="!restoring && !dryRunning"
      style="width: min(640px, calc(100vw - 32px))"
    >
      <div v-if="restoreTarget" class="flex flex-col gap-4">
        <dl class="m-kv">
          <dt>{{ t('fields.created_at') }}</dt>
          <dd><TimeText :value="restoreTarget.created_at" mode="absolute" /></dd>
          <dt>{{ t('fields.kind') }}</dt>
          <dd>{{ enumLabel(restoreTarget.kind) || '—' }}</dd>
          <dt>{{ t('fields.size') }}</dt>
          <dd class="num">{{ formatBytes(restoreTarget.size) }}</dd>
          <dt>SHA-256</dt>
          <dd class="mono break-all text-[12px]">{{ restoreTarget.sha256 || '—' }}</dd>
        </dl>
        <NInput
          v-if="restoreTarget.encrypted"
          v-model:value="passphrase"
          type="password"
          show-password-on="click"
          :placeholder="t('bak.passphrase')"
          :disabled="restoring || restoreResult !== undefined"
          :input-props="{ autocomplete: 'off' }"
          @update:value="dryResult = undefined"
        />
        <NSteps :current="restoreStep" size="small">
          <NStep :title="t('bak.dryRun')" />
          <NStep :title="t('bak.restoreRun')" />
        </NSteps>

        <div class="flex flex-col gap-2">
          <div>
            <NButton secondary :loading="dryRunning" :disabled="restoring || restoreResult !== undefined" @click="runDry">
              {{ t('bak.dryRunRun') }}
            </NButton>
          </div>
          <AsyncState v-if="dryError" :error="dryError" :path="`/api/v1/admin/backups/${restoreTarget.id}/restore`" compact @retry="runDry" />
          <template v-else-if="dryResult !== undefined">
            <NAlert :type="dryOk ? 'success' : 'error'" :show-icon="false" class="text-[12.5px]">
              {{ dryOk ? t('bak.dryRunOk') : t('bak.dryRunFailed') }}
            </NAlert>
            <CodeBlock v-if="dryResult" :code="dryResult" max-height="220px" />
          </template>
        </div>

        <div v-if="dryOk && restoreResult === undefined" class="flex flex-col gap-2 rounded-md border border-bad/40 bg-bad-soft p-3">
          <p class="m-0 text-[12.5px] text-ink">{{ t('bak.restoreConfirm', { word: CONFIRM_WORD }) }}</p>
          <div class="flex flex-wrap items-center gap-2">
            <NInput v-model:value="confirmText" class="mono" :placeholder="CONFIRM_WORD" style="max-width: 220px" />
            <NButton type="error" :loading="restoring" :disabled="confirmText !== CONFIRM_WORD" @click="runRestore">
              {{ restarting ? t('bak.restarting') : t('bak.restoreRun') }}
            </NButton>
          </div>
        </div>

        <template v-if="restoreResult !== undefined">
          <NAlert v-if="restoreOutcome === 'manual'" type="warning" :title="t('bak.restoreManualTitle')" class="text-[12.5px]">
            <p class="m-0 whitespace-pre-wrap">{{ restoreInstructions }}</p>
          </NAlert>
          <NAlert v-else-if="restoreOutcome === 'timeout'" type="warning" class="text-[12.5px]">
            {{ t('bak.restoreTimeout') }}
          </NAlert>
          <NAlert v-else type="success" :show-icon="false" class="text-[12.5px]">{{ t('bak.restoreDone') }}</NAlert>
          <CodeBlock v-if="restoreResult" :code="restoreResult" max-height="200px" />
        </template>

        <div class="flex justify-end">
          <NButton :disabled="restoring" @click="restoreShow = false">{{ t('common.close') }}</NButton>
        </div>
      </div>
    </NModal>
  </div>
</template>
