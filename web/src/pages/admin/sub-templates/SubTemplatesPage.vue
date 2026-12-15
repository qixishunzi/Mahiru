<script setup lang="ts">
import { computed, h, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NButton, NDataTable, NInput, NSelect, NSwitch, NTag, type DataTableColumns } from 'naive-ui'
import { Eye, Pencil, Plus, Search, Star, Trash2 } from '@lucide/vue'
import type { SubscriptionTemplate } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { templateApi, BLANK_TEMPLATES, type FileFormat, type FileFormatInfo } from '@/api/templates'
import { useAuthStore } from '@/stores/auth'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import AppDialog from '@/components/common/AppDialog.vue'
import RefLink from '@/components/common/RefLink.vue'
import TimeText from '@/components/common/TimeText.vue'
import TemplateSourcePicker from '@/components/templates/TemplateSourcePicker.vue'

// 订阅模板: config file templates by format (bundled, uploaded, fetched from a
// link or written here; offered to users and one default per format) and
// the generator's rule templates.
const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('sub_templates:write'))
const { isMobile } = useBreakpoint()

const rows = ref<SubscriptionTemplate[]>([])
const formats = ref<FileFormatInfo[]>([])
const loading = ref(false)
async function load() {
  loading.value = true
  try {
    const list = await resourceApi.all<SubscriptionTemplate>('subscription-templates')
    rows.value = list.sort((a, b) => Number(!!b.builtin) - Number(!!a.builtin) || a.name.localeCompare(b.name))
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}
onMounted(async () => {
  void load()
  formats.value = await templateApi.formats().catch(() => [])
})

const formatName = (f: string) => formats.value.find((x) => x.format === f)?.name ?? f
const tab = ref('all')
const tabs = computed(() => [
  { key: 'all', label: t('ftpl.all') },
  ...formats.value.map((f) => ({ key: f.format, label: f.name })),
  { key: 'rules', label: t('ftpl.rulesKind') },
  { key: 'user', label: t('ftpl.userOwned') },
])
const q = ref('')
const shown = computed(() =>
  rows.value.filter((r) => {
    if (q.value.trim() && !r.name.toLowerCase().includes(q.value.trim().toLowerCase())) return false
    const own = !!r.owner_user_id
    if (tab.value === 'user') return own
    if (own) return false
    if (tab.value === 'all') return true
    if (tab.value === 'rules') return r.kind !== 'file'
    return r.kind === 'file' && r.format === tab.value
  }),
)

const openEditor = (id: string) => router.push({ name: 'sub-template-editor', params: { id } })

const busy = ref<string | null>(null)
async function patch(r: SubscriptionTemplate, body: Partial<SubscriptionTemplate>) {
  busy.value = r.id
  try {
    await resourceApi.update('subscription-templates', r.id, body as Record<string, unknown>)
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = null
  }
}
async function remove(r: SubscriptionTemplate) {
  if (!(await confirmDialog({ content: t('ftpl.deleteConfirm', { name: r.name }), danger: true }))) return
  try {
    await resourceApi.remove('subscription-templates', r.id)
    feedback.success(t('ftpl.deleted'))
    await load()
  } catch (e) {
    reportError(e)
  }
}

const columns = computed<DataTableColumns<SubscriptionTemplate>>(() => [
  {
    key: 'name',
    title: t('ftpl.name'),
    ellipsis: { tooltip: true },
    render: (r) =>
      h('span', { class: 'inline-flex items-center gap-1.5' }, [
        h('a', { class: 'm-link cursor-pointer', onClick: () => openEditor(r.id) }, r.name),
        r.builtin ? h(NTag, { size: 'tiny', bordered: false }, () => t('ftpl.builtin')) : null,
      ]),
  },
  {
    key: 'format',
    title: t('ftpl.format'),
    width: 128,
    render: (r) => (r.kind === 'file' ? formatName(r.format) : t('ftpl.rulesKind')),
  },
  ...(tab.value === 'user'
    ? [
        {
          key: 'owner_user_id',
          title: t('ftpl.owner'),
          width: 160,
          render: (r: SubscriptionTemplate) => (r.owner_user_id ? h(RefLink, { resource: 'users', id: r.owner_user_id }) : '—'),
        },
      ]
    : [
        {
          key: 'user_visible',
          title: t('ftpl.visible'),
          width: 88,
          render: (r: SubscriptionTemplate) =>
            r.kind === 'file'
              ? h(NSwitch, {
                  size: 'small',
                  value: r.user_visible,
                  disabled: !canWrite.value || busy.value === r.id,
                  'onUpdate:value': (v: boolean) => patch(r, { user_visible: v }),
                })
              : '—',
        },
        {
          key: 'is_default',
          title: t('ftpl.isDefault'),
          width: 76,
          render: (r: SubscriptionTemplate) =>
            h(
              NButton,
              {
                size: 'tiny',
                quaternary: true,
                disabled: !canWrite.value || busy.value === r.id,
                'aria-label': r.is_default ? t('ftpl.defaultOff') : t('ftpl.defaultOn'),
                title: r.is_default ? t('ftpl.defaultOff') : t('ftpl.defaultOn'),
                onClick: () => patch(r, { is_default: !r.is_default }),
              },
              { icon: () => h(Star, { size: 15, class: r.is_default ? 'fill-current text-warn' : 'text-ink-3' }) },
            ),
        },
      ]),
  { key: 'updated_at', title: t('ftpl.updated'), width: 110, render: (r) => h(TimeText, { value: r.updated_at }) },
  {
    key: 'actions',
    title: '',
    width: 116,
    render: (r) =>
      h('span', { class: 'inline-flex items-center justify-end gap-1' }, [
        h(
          NButton,
          { size: 'tiny', secondary: true, onClick: () => openEditor(r.id) },
          {
            icon: () => h(canWrite.value ? Pencil : Eye, { size: 13 }),
            default: () => (canWrite.value ? t('ftpl.edit') : t('common.view')),
          },
        ),
        canWrite.value && !r.builtin
          ? h(
              NButton,
              { size: 'tiny', quaternary: true, type: 'error', 'aria-label': t('ftpl.delete'), onClick: () => remove(r) },
              { icon: () => h(Trash2, { size: 14 }) },
            )
          : null,
      ]),
  },
])

// ---- new template ----
const createShow = ref(false)
const draft = ref({ kind: 'clash' as FileFormat | 'rules', name: '', content: '', source_url: '' })
const creating = ref(false)
function openCreate() {
  const f = tab.value !== 'all' && tab.value !== 'rules' && tab.value !== 'user' ? (tab.value as FileFormat) : 'clash'
  draft.value = { kind: tab.value === 'rules' ? 'rules' : f, name: '', content: '', source_url: '' }
  createShow.value = true
}
const kindOptions = computed(() => [
  ...formats.value.map((f) => ({ label: f.name, value: f.format })),
  { label: t('ftpl.rulesKind'), value: 'rules' },
])
function onKind(k: FileFormat | 'rules') {
  const wasBlank = Object.values(BLANK_TEMPLATES).includes(draft.value.content)
  draft.value.kind = k
  if (wasBlank && k !== 'rules') draft.value.content = BLANK_TEMPLATES[k]
}
function onDetected(d: { format?: FileFormat; name?: string; url?: string }) {
  if (d.format) draft.value.kind = d.format
  if (d.name && !draft.value.name) draft.value.name = d.name
  if (d.url) draft.value.source_url = d.url
}
const canCreate = computed(() => !!draft.value.name.trim() && (draft.value.kind === 'rules' || !!draft.value.content.trim()))
async function create() {
  if (!canCreate.value || creating.value) return
  creating.value = true
  const d = draft.value
  const body: Record<string, unknown> =
    d.kind === 'rules'
      ? { name: d.name.trim(), kind: 'rules' }
      : { name: d.name.trim(), kind: 'file', format: d.kind, content: d.content, source_url: d.source_url }
  try {
    const row = await resourceApi.create<SubscriptionTemplate>('subscription-templates', body)
    createShow.value = false
    await openEditor(row.id)
  } catch (e) {
    reportError(e)
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader :title="t('ftpl.title')">
      <NButton v-if="canWrite" type="primary" @click="openCreate">
        <template #icon><Plus :size="15" /></template>
        {{ t('ftpl.create') }}
      </NButton>
    </PageHeader>
    <section class="m-panel overflow-hidden">
      <div class="flex flex-wrap items-center gap-2.5 border-b border-line px-4 py-3">
        <NInput v-model:value="q" size="small" clearable :placeholder="t('common.searchPlaceholder')" style="width: 220px; max-width: 100%">
          <template #prefix><Search :size="14" class="text-ink-3" /></template>
        </NInput>
        <NSelect
          v-model:value="tab"
          size="small"
          :options="tabs.map((x) => ({ label: x.label, value: x.key }))"
          :consistent-menu-width="false"
          style="width: 160px"
        />
      </div>
      <!-- phones: one card per template -->
      <ul v-if="isMobile" class="m-0 list-none divide-y divide-line p-0">
        <li v-if="!shown.length" class="py-8 text-center text-[12.5px] text-ink-3">{{ loading ? '…' : t('ftpl.empty') }}</li>
        <li v-for="r in shown" :key="r.id" class="flex flex-col gap-2 px-4 py-3">
          <div class="flex min-w-0 items-center gap-2">
            <a class="m-link min-w-0 cursor-pointer truncate font-medium" @click="openEditor(r.id)">{{ r.name }}</a>
            <NTag v-if="r.builtin" size="tiny" :bordered="false" class="flex-none">{{ t('ftpl.builtin') }}</NTag>
            <NButton
              v-if="tab !== 'user'"
              size="small"
              quaternary
              class="ml-auto flex-none"
              :disabled="!canWrite || busy === r.id"
              :aria-label="r.is_default ? t('ftpl.defaultOff') : t('ftpl.defaultOn')"
              @click="patch(r, { is_default: !r.is_default })"
            >
              <template #icon><Star :size="16" :class="r.is_default ? 'fill-current text-warn' : 'text-ink-3'" /></template>
            </NButton>
          </div>
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px] text-ink-2">
            <span>{{ r.kind === 'file' ? formatName(r.format) : t('ftpl.rulesKind') }}</span>
            <RefLink v-if="tab === 'user' && r.owner_user_id" :id="r.owner_user_id" resource="users" />
            <label v-if="tab !== 'user' && r.kind === 'file'" class="inline-flex items-center gap-1.5">
              <NSwitch
                size="small"
                :value="r.user_visible"
                :disabled="!canWrite || busy === r.id"
                @update:value="(v: boolean) => patch(r, { user_visible: v })"
              />
              {{ t('ftpl.visible') }}
            </label>
            <TimeText :value="r.updated_at" class="ml-auto text-[12px] text-ink-3" />
          </div>
          <div class="flex gap-2">
            <NButton size="small" secondary class="flex-1" @click="openEditor(r.id)">
              <template #icon><component :is="canWrite ? Pencil : Eye" :size="14" /></template>
              {{ canWrite ? t('ftpl.edit') : t('common.view') }}
            </NButton>
            <NButton v-if="canWrite && !r.builtin" size="small" secondary type="error" :aria-label="t('ftpl.delete')" @click="remove(r)">
              <template #icon><Trash2 :size="15" /></template>
            </NButton>
          </div>
        </li>
      </ul>
      <NDataTable
        v-else
        size="small"
        :columns="columns"
        :data="shown"
        :loading="loading"
        :row-key="(r: SubscriptionTemplate) => r.id"
        :bordered="false"
        table-layout="fixed"
        :scroll-x="640"
      >
        <template #empty>
          <span class="text-[12.5px] text-ink-3">{{ t('ftpl.empty') }}</span>
        </template>
      </NDataTable>
    </section>

    <AppDialog v-model:show="createShow" :title="t('ftpl.create')" :width="620">
      <div class="flex flex-col gap-3">
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <NSelect :value="draft.kind" :options="kindOptions" @update:value="onKind" />
          <NInput v-model:value="draft.name" :placeholder="t('ftpl.name')" maxlength="128" />
        </div>
        <TemplateSourcePicker
          v-if="draft.kind !== 'rules'"
          v-model:content="draft.content"
          :format="draft.kind"
          allow-link
          :fetcher="templateApi.fetch"
          @detected="onDetected"
        />
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <NButton @click="createShow = false">{{ t('common.cancel') }}</NButton>
          <NButton type="primary" :disabled="!canCreate" :loading="creating" @click="create">{{ t('common.create') }}</NButton>
        </div>
      </template>
    </AppDialog>
  </div>
</template>
