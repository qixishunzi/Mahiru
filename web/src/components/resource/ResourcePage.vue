<script setup lang="ts">
import { computed, defineAsyncComponent, h, inject, onBeforeUnmount, onMounted, reactive, ref, shallowRef, useSlots, watch, type VNodeChild } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, RouterLink } from 'vue-router'
import {
  NButton,
  NCheckbox,
  NDataTable,
  NDropdown,
  NInput,
  NPagination,
  NSelect,
  NSwitch,
  type DataTableColumns,
  type DataTableSortState,
  type DropdownOption,
} from 'naive-ui'
import { ClipboardCopy, Ellipsis, Link2, Pencil, Plus, Search, SlidersHorizontal, Trash2, X } from '@lucide/vue'
import type { BatchResultItem, MetaField, ResourceMeta, ResourceRow } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { useMetaStore } from '@/stores/meta'
import { useAuthStore } from '@/stores/auth'
import { useRefStore, displayName } from '@/stores/refs'
import { enumLabel, fieldLabel, resourceLabel } from '@/utils/labels'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { confirmResourceDelete } from '@/composables/useResourceDelete'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { useViewMode } from '@/composables/useViewMode'
import { usePolling } from '@/composables/useAsync'
import { IN_HUB } from '@/layouts/hub'
import PageHeader from '@/components/common/PageHeader.vue'
import AppDialog from '@/components/common/AppDialog.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import ViewToggle from '@/components/common/ViewToggle.vue'
import RefSelect from './RefSelect.vue'
import { renderValue } from './renderValue'
import type { ExtraColumn, FormMode, FormModel, ResourceOverrides, ResourcePageContext, RowAction } from './types'

const FieldInput = defineAsyncComponent(() => import('./FieldInput.vue'))
const ResourceForm = defineAsyncComponent(() => import('./ResourceForm.vue'))
const ReferencesDrawer = defineAsyncComponent(() => import('./ReferencesDrawer.vue'))

const props = withDefaults(
  defineProps<{
    resource: string
    /** Page title (already translated). Defaults to the resource label. */
    title?: string
    /** Not shown (pages carry no description line); accepted so older callers still type-check. */
    subtitle?: string
    /** Filters always applied to the list and used as create defaults. */
    fixedQuery?: Record<string, string>
    overrides?: ResourceOverrides
    /** Inside tabs/details: no page header, no URL sync. */
    embedded?: boolean
    pageSize?: number
  }>(),
  { embedded: false, pageSize: 20 },
)

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const metaStore = useMetaStore()
const auth = useAuthStore()
const refStore = useRefStore()
const { isMobile } = useBreakpoint()
const inHub = inject(IN_HUB, false)
const slots = useSlots()

const meta = shallowRef<ResourceMeta | null>(metaStore.peek(props.resource))
const metaError = shallowRef<unknown>(null)
const metaMissing = ref(false)

const rows = ref<ResourceRow[]>([])
const total = ref(0)
const loading = ref(true)
const listError = shallowRef<unknown>(null)
const checked = ref<string[]>([])

const state = reactive({
  page: 1,
  pageSize: props.pageSize,
  q: '',
  sort: '' as string,
  order: '' as '' | 'asc' | 'desc',
  filters: {} as Record<string, string>,
})

// ---------------------------------------------------------------------------
// permissions
// ---------------------------------------------------------------------------
const canRead = computed(() => !!meta.value && auth.can(`${meta.value.perm}:read`))
const canWrite = computed(() => !!meta.value && auth.can(`${meta.value.perm}:write`))
const canCreate = computed(() => canWrite.value && !!meta.value?.can_create && props.overrides?.canCreate !== false)
const canEdit = computed(() => canWrite.value && !!meta.value?.can_update && props.overrides?.canEdit !== false)
const canDelete = computed(() => canWrite.value && !!meta.value?.can_delete && props.overrides?.canDelete !== false)

const batchActions = computed(() => {
  if (!meta.value || !canWrite.value) return []
  return meta.value.batch_actions.filter((a) => (a === 'delete' ? canDelete.value : a === 'update' ? canEdit.value : true))
})

// ---------------------------------------------------------------------------
// meta + URL state
// ---------------------------------------------------------------------------
const titleField = computed(() => {
  if (props.overrides?.titleField) return props.overrides.titleField
  const names = meta.value?.fields.map((f) => f.name) ?? []
  return ['name', 'username', 'title', 'subject', 'address'].find((n) => names.includes(n)) ?? null
})

const filterFields = computed(() =>
  (meta.value?.fields ?? []).filter(
    (f) => f.filter && !(f.name in (props.fixedQuery ?? {})) && !props.overrides?.hideFilters?.includes(f.name),
  ),
)
const searchable = computed(() => !props.overrides?.hideSearch && (meta.value?.fields ?? []).some((f) => f.search))

const STANDARD_QUERY_KEYS = new Set(['q', 'page', 'page_size', 'sort', 'order', 'open', 'tab'])

function hasExtraQueryParams(): boolean {
  if (props.embedded) return false
  return Object.keys(route.query).some((k) => !STANDARD_QUERY_KEYS.has(k) && typeof route.query[k] === 'string' && !!route.query[k])
}

function readBaseUrl() {
  if (props.embedded) return
  const q = route.query
  state.q = typeof q.q === 'string' ? q.q : ''
  state.page = Number(q.page) > 0 ? Number(q.page) : 1
  if (Number(q.page_size) > 0) state.pageSize = Math.min(200, Number(q.page_size))
  state.sort = typeof q.sort === 'string' ? q.sort : ''
  state.order = q.order === 'asc' || q.order === 'desc' ? q.order : ''
}

const filterDrafts = reactive<Record<string, string>>({})
const filterTimers = new Map<string, ReturnType<typeof setTimeout>>()

function syncFilterDrafts(f: Record<string, string>) {
  for (const k of Object.keys(filterDrafts)) {
    if (!(k in f)) delete filterDrafts[k]
  }
  for (const [k, v] of Object.entries(f)) filterDrafts[k] = v
}

function clearPendingTimers() {
  if (qTimer) {
    clearTimeout(qTimer)
    qTimer = null
  }
  for (const timer of filterTimers.values()) clearTimeout(timer)
  filterTimers.clear()
}

function readFilterUrl() {
  if (props.embedded) return
  const q = route.query
  const f: Record<string, string> = {}
  for (const field of filterFields.value) {
    const v = q[field.name]
    if (typeof v === 'string' && v) f[field.name] = v
  }
  state.filters = f
  syncFilterDrafts(f)
}

function writeUrl() {
  if (props.embedded) return
  const query: Record<string, string> = {}
  for (const [k, v] of Object.entries(route.query)) {
    if (typeof v === 'string' && !['q', 'page', 'page_size', 'sort', 'order', ...filterFields.value.map((f) => f.name)].includes(k)) {
      query[k] = v
    }
  }
  if (state.q) query.q = state.q
  if (state.page > 1) query.page = String(state.page)
  if (state.pageSize !== props.pageSize) query.page_size = String(state.pageSize)
  if (state.sort) {
    query.sort = state.sort
    if (state.order) query.order = state.order
  }
  for (const [k, v] of Object.entries(state.filters)) if (v) query[k] = v
  void router.replace({ query })
}

async function loadMeta() {
  metaError.value = null
  metaMissing.value = false
  try {
    const m = await metaStore.get(props.resource)
    meta.value = m
    metaMissing.value = !m
  } catch (e) {
    metaError.value = e
  }
}

// ---------------------------------------------------------------------------
// list loading
// ---------------------------------------------------------------------------
let seq = 0
/** `silent`: a background refresh that shows no spinner and keeps the rows on failure. */
async function load(silent = false, allowWithoutMeta = false, clamped = false) {
  if (!meta.value && !allowWithoutMeta) return
  const my = ++seq
  if (!silent) {
    loading.value = true
    listError.value = null
  }
  try {
    const query: Record<string, string | number> = {
      page: state.page,
      page_size: state.pageSize,
      ...(props.fixedQuery ?? {}),
    }
    for (const [name, value] of Object.entries(state.filters)) {
      query[name] = props.overrides?.columns?.[name]?.filterValue?.(value) ?? value
    }
    if (state.q) query.q = state.q
    if (state.sort) {
      query.sort = state.sort
      query.order = state.order || 'desc'
    }
    const r = await resourceApi.list(props.resource, query)
    if (my !== seq) return
    if (!clamped && r.items.length === 0 && r.meta.total > 0 && state.page > 1) {
      state.page = Math.max(1, Math.ceil(r.meta.total / state.pageSize))
      writeUrl()
      await load(silent, allowWithoutMeta, true)
      return
    }
    rows.value = r.items
    total.value = r.meta.total
    refStore.seed(props.resource, r.items)
    // drop selections that are no longer visible
    const ids = new Set(r.items.map((x) => x.id))
    checked.value = checked.value.filter((id) => ids.has(id))
  } catch (e) {
    if (my !== seq || silent) return
    listError.value = e
    rows.value = []
  } finally {
    if (my === seq && !silent) loading.value = false
  }
}

async function reload() {
  await load()
}

let qTimer: ReturnType<typeof setTimeout> | null = null
function onSearch(v: string) {
  state.q = v
  if (qTimer) clearTimeout(qTimer)
  qTimer = setTimeout(() => {
    state.page = 1
    writeUrl()
    void load()
  }, 300)
}

function setFilter(name: string, v: string | null | undefined) {
  const next = { ...state.filters }
  if (v === null || v === undefined || v === '') {
    delete next[name]
    delete filterDrafts[name]
  } else {
    next[name] = v
    filterDrafts[name] = v
  }
  state.filters = next
  state.page = 1
  writeUrl()
  void load()
}

function onFilterDraft(name: string, v: string) {
  filterDrafts[name] = v
  const prev = filterTimers.get(name)
  if (prev) clearTimeout(prev)
  filterTimers.set(
    name,
    setTimeout(() => {
      filterTimers.delete(name)
      if ((state.filters[name] ?? '') !== (filterDrafts[name] ?? '')) {
        setFilter(name, filterDrafts[name] ?? '')
      }
    }, 300),
  )
}

function commitFilterDraft(name: string) {
  const prev = filterTimers.get(name)
  if (prev) {
    clearTimeout(prev)
    filterTimers.delete(name)
  }
  const v = filterDrafts[name] ?? ''
  if ((state.filters[name] ?? '') !== v) setFilter(name, v)
}

function clearFilterDraft(name: string) {
  const prev = filterTimers.get(name)
  if (prev) {
    clearTimeout(prev)
    filterTimers.delete(name)
  }
  setFilter(name, null)
}

function clearFilters() {
  clearPendingTimers()
  syncFilterDrafts({})
  state.filters = {}
  state.q = ''
  state.page = 1
  writeUrl()
  void load()
}

const hasActiveFilters = computed(() => !!state.q || Object.keys(state.filters).length > 0)

// Resources with many filterable fields keep the toolbar to one row: the
// first few filters are inline, the rest open on demand (auto-open when one
// of them is active, e.g. from a drill-down link). On a phone every filter
// waits behind the button so the list starts right below the search box.
const inlineFilters = computed(() => (isMobile.value ? 0 : 4))
const moreFilters = ref(false)
const extraFilterCount = computed(() => Math.max(0, filterFields.value.length - inlineFilters.value))
const activeExtraFilters = computed(() => filterFields.value.slice(inlineFilters.value).filter((f) => !!state.filters[f.name]).length)
const shownFilterFields = computed(() =>
  moreFilters.value || activeExtraFilters.value ? filterFields.value : filterFields.value.slice(0, inlineFilters.value),
)

// ---------------------------------------------------------------------------
// drawer / form
// ---------------------------------------------------------------------------
const formShow = ref(false)
const formMounted = ref(false)
const formMode = ref<FormMode>('create')
const formRow = shallowRef<ResourceRow | null>(null)
const formDefaults = ref<FormModel>({})
const refsShow = ref(false)
const refsMounted = ref(false)
const refsRow = shallowRef<ResourceRow | null>(null)

watch(formShow, (v) => {
  if (v) formMounted.value = true
})
watch(refsShow, (v) => {
  if (v) refsMounted.value = true
})

const ctx: ResourcePageContext = {
  get meta() {
    return meta.value!
  },
  reload,
  openCreate: (defaults?: FormModel) => openCreate(defaults),
  openEdit: (row: ResourceRow) => openEdit(row),
  selected: () => rows.value.filter((r) => checked.value.includes(r.id)),
  clearSelection: () => {
    checked.value = []
  },
}

function openCreate(defaults?: FormModel) {
  if (props.overrides?.create && !defaults) {
    props.overrides.create(ctx)
    return
  }
  formMode.value = 'create'
  formRow.value = null
  formDefaults.value = { ...(props.fixedQuery ?? {}), ...(defaults ?? {}) }
  formShow.value = true
}

function openEdit(row: ResourceRow) {
  // the override may decline (return false) to use the generic drawer for this row
  if (props.overrides?.edit && props.overrides.edit(row, ctx) !== false) return
  formMode.value = 'edit'
  formRow.value = row
  formShow.value = true
}

function onSaved(row: ResourceRow) {
  const mode = formMode.value
  void load()
  if (props.overrides?.afterSave) {
    void Promise.resolve(props.overrides.afterSave(row, mode)).catch((e: unknown) => reportError(e))
  }
}

// `?open=<id>` opens that object's drawer (also for embedded pages, e.g. the
// active tab), then removes the parameter.
async function openFromQuery() {
  const id = route.query.open
  if (typeof id !== 'string' || !id || !meta.value) return
  try {
    const row = await resourceApi.get(props.resource, id)
    openEdit(row)
  } catch (e) {
    reportError(e)
  }
  const query = { ...route.query }
  delete query.open
  void router.replace({ query })
}

async function removeRow(row: ResourceRow) {
  const label = rowLabel(row)
  const ok = await confirmResourceDelete(props.resource, row.id, label)
  if (ok) {
    refStore.invalidate(props.resource, row.id)
    void load()
  }
}

async function toggleBool(row: ResourceRow, field: string, value: boolean) {
  const prev = row[field]
  row[field] = value
  try {
    const saved = await resourceApi.update(props.resource, row.id, { [field]: value })
    Object.assign(row, saved)
  } catch (e) {
    row[field] = prev
    reportError(e)
  }
}

function rowLabel(row: ResourceRow): string {
  const tf = titleField.value
  const v = tf ? row[tf] : null
  return typeof v === 'string' && v ? v : displayName(row) || row.id
}

// ---------------------------------------------------------------------------
// batch
// ---------------------------------------------------------------------------
const batchUpdateShow = ref(false)
const batchField = ref<string | null>(null)
const batchValue = ref<unknown>(null)
const batchRunning = ref(false)
const batchEditable = computed(() =>
  (meta.value?.fields ?? []).filter(
    (f) => !f.read_only && !f.immutable && !f.hidden && f.type !== 'secret' && f.type !== 'json' && f.name !== titleField.value,
  ),
)
const batchFieldMeta = computed(() => batchEditable.value.find((f) => f.name === batchField.value) ?? null)

function defaultBatchValue(f: MetaField | null): unknown {
  if (!f) return null
  if (f.default !== undefined) return JSON.parse(JSON.stringify(f.default))
  switch (f.type) {
    case 'bool':
      return false
    case 'int':
    case 'float':
    case 'bytes':
    case 'bps':
      return f.min !== undefined ? Math.max(0, f.min) : 0
    case 'enum':
      return f.enum?.find((v) => v !== '') ?? f.enum?.[0] ?? ''
    case 'refs':
    case 'tags':
    case 'cidrs':
      return []
    case 'ref':
    case 'datetime':
    case 'json':
      return null
    default:
      return ''
  }
}

const batchValueInvalid = computed(() => {
  const f = batchFieldMeta.value
  if (!f) return true
  if (f.required && (batchValue.value === null || batchValue.value === undefined || batchValue.value === '')) return true
  if ((f.type === 'bool' || f.type === 'int' || f.type === 'float' || f.type === 'bytes' || f.type === 'bps') && batchValue.value === null) {
    return true
  }
  return false
})

function onBatchFieldChange(name: string) {
  batchField.value = name
  batchValue.value = defaultBatchValue(batchEditable.value.find((f) => f.name === name) ?? null)
}

function summarize(results: unknown) {
  if (!Array.isArray(results)) {
    feedback.success(t('common.done'))
    return
  }
  const items = results as BatchResultItem[]
  const ok = items.filter((i) => i.ok).length
  const failed = items.filter((i) => !i.ok)
  if (!failed.length) {
    feedback.success(t('resource.batchResult', { ok, fail: 0 }))
    return
  }
  const lines = failed
    .slice(0, 8)
    .map(
      (f) =>
        `${rows.value.find((r) => r.id === f.id) ? rowLabel(rows.value.find((r) => r.id === f.id)!) : f.id}: ${f.error?.message ?? f.error?.code ?? ''}`,
    )
  reportError(new Error(`${t('resource.batchResult', { ok, fail: failed.length })}\n${lines.join('\n')}`), t('resource.batchFailures'))
}

async function runBatch(action: string, payload?: unknown): Promise<boolean> {
  if (!checked.value.length || batchRunning.value) return false
  batchRunning.value = true
  try {
    const res = await resourceApi.batch<unknown>(props.resource, { action, ids: [...checked.value], payload })
    refStore.invalidate(props.resource)
    summarize(res)
    checked.value = []
    void load()
    return true
  } catch (e) {
    reportError(e)
    return false
  } finally {
    batchRunning.value = false
  }
}

async function onBatch(action: string) {
  if (action === 'delete') {
    const ok = await confirmDialog({ content: t('resource.batchDeleteConfirm', { n: checked.value.length }), danger: true })
    if (ok) await runBatch('delete')
    return
  }
  if (action === 'update') {
    const first = batchEditable.value[0] ?? null
    batchField.value = first?.name ?? null
    batchValue.value = defaultBatchValue(first)
    batchUpdateShow.value = true
    return
  }
  const def = props.overrides?.batchActions?.find((b) => b.key === action)
  if (def?.confirm) {
    const ok = await confirmDialog({ content: def.confirm, danger: def.danger })
    if (!ok) return
  }
  let payload: unknown = undefined
  if (def?.payload) {
    payload = await def.payload(ctx.selected())
    if (payload === undefined) return
  }
  await runBatch(action, payload)
}

async function submitBatchUpdate() {
  if (!batchField.value || batchRunning.value) return
  if (await runBatch('update', { [batchField.value]: batchValue.value })) {
    batchUpdateShow.value = false
  }
}

function batchLabel(action: string): string {
  if (action === 'delete') return t('resource.batchDelete')
  if (action === 'update') return t('resource.batchUpdate')
  return props.overrides?.batchActions?.find((b) => b.key === action)?.label ?? enumLabel(action)
}

// ---------------------------------------------------------------------------
// columns
// ---------------------------------------------------------------------------
const listFields = computed<MetaField[]>(() => {
  const fields = meta.value?.fields ?? []
  const order = props.overrides?.columnOrder
  const fixed = props.fixedQuery ?? {}
  if (order) return order.map((n) => fields.find((f) => f.name === n)).filter((f): f is MetaField => !!f && !(f.name in fixed))
  return fields.filter((f) => f.list && !(f.name in fixed))
})

function rowActionsFor(row: ResourceRow): RowAction[] {
  return (props.overrides?.rowActions ?? []).filter((a) => (!a.perm || auth.can(a.perm)) && (!a.show || a.show(row)))
}

function actionMenu(row: ResourceRow): DropdownOption[] {
  const opts: DropdownOption[] = []
  for (const a of rowActionsFor(row)) {
    opts.push({
      key: `x:${a.key}`,
      label: a.label,
      icon: a.icon ? () => h(a.icon!, { size: 15 }) : undefined,
      props: a.danger ? { style: 'color: var(--m-danger)' } : undefined,
    })
  }
  if (opts.length) opts.push({ type: 'divider', key: 'd1' })
  opts.push({ key: 'refs', label: t('resource.viewReferences'), icon: () => h(Link2, { size: 15 }) })
  opts.push({ key: 'copy', label: t('resource.copyId'), icon: () => h(ClipboardCopy, { size: 15 }) })
  if (canDelete.value) {
    opts.push({ type: 'divider', key: 'd2' })
    opts.push({
      key: 'delete',
      label: t('common.delete'),
      icon: () => h(Trash2, { size: 15 }),
      props: { style: 'color: var(--m-danger)' },
    })
  }
  return opts
}

async function onAction(row: ResourceRow, key: string) {
  if (key === 'refs') {
    refsRow.value = row
    refsShow.value = true
  } else if (key === 'copy') {
    const { copyText } = await import('@/utils/browser')
    if (await copyText(row.id)) feedback.success(t('resource.idCopied'))
    else feedback.error(t('common.copyFailed'))
  } else if (key === 'delete') {
    await removeRow(row)
  } else if (key.startsWith('x:')) {
    const a = rowActionsFor(row).find((x) => x.key === key.slice(2))
    if (a) {
      try {
        await a.handler(row, ctx)
      } catch (e) {
        reportError(e)
      }
    }
  }
}

function titleCell(row: ResourceRow): VNodeChild {
  const label = rowLabel(row)
  const to = props.overrides?.rowLink?.(row)
  const body = to
    ? h(RouterLink, { to, class: 'm-link font-medium' }, () => label)
    : canEdit.value || !canWrite.value
      ? h(
          'a',
          {
            href: '#',
            class: 'm-link font-medium',
            onClick: (e: MouseEvent) => {
              e.preventDefault()
              openEdit(row)
            },
          },
          label,
        )
      : h('span', { class: 'font-medium' }, label)
  // ids stay out of the list ("copy id" is in the row menu)
  return h('span', { class: 'block min-w-0 truncate', title: label }, [body])
}

function defaultColumnWidth(f: MetaField): number | undefined {
  if (f.type === 'bool') return 88
  if (f.type === 'enum' || f.name === 'status' || f.name === 'state' || f.name === 'health') return 116
  if (f.type === 'int' || f.type === 'float' || f.type === 'bytes' || f.type === 'bps') return 108
  if (f.type === 'datetime') return 152
  if (f.type === 'ref') return 148
  return undefined
}

function toExtraColumn(x: ExtraColumn) {
  return {
    key: x.key,
    title: x.title,
    width: x.width ?? (x.minWidth !== undefined ? undefined : 160),
    minWidth: x.minWidth,
    render: x.render,
  }
}

const columns = computed<DataTableColumns<ResourceRow>>(() => {
  if (!meta.value) return []
  const cols: DataTableColumns<ResourceRow> = []
  // nothing is pinned on the left: wide tables scroll as a whole (the row actions stay on the right)
  if (batchActions.value.length) cols.push({ type: 'selection', width: 44 })
  const tf = titleField.value
  if (tf) {
    cols.push({
      key: tf,
      title: props.overrides?.columns?.[tf]?.title ?? fieldLabel(tf),
      // browsers ignore min-width on table columns, so pages with long names give the title a real width
      width: props.overrides?.columns?.[tf]?.width,
      minWidth: props.overrides?.columns?.[tf]?.minWidth ?? 180,
      sorter: meta.value.fields.find((f) => f.name === tf)?.sort ? true : undefined,
      sortOrder: state.sort === tf ? (state.order === 'asc' ? 'ascend' : 'descend') : false,
      render: props.overrides?.columns?.[tf]?.render ?? titleCell,
    })
  }
  const extras = props.overrides?.extraColumns ?? []
  const pushExtrasAfter = (name: string) => {
    for (const x of extras.filter((e) => e.after === name)) {
      cols.push(toExtraColumn(x))
    }
  }
  if (tf) pushExtrasAfter(tf)
  for (const f of listFields.value) {
    if (f.name === tf) continue
    const o = props.overrides?.columns?.[f.name]
    if (o?.hidden) continue
    const boolToggle = f.type === 'bool' && !f.read_only && canEdit.value && !o?.render
    cols.push({
      key: f.name,
      title: o?.title ?? fieldLabel(f.name),
      width: o?.width ?? defaultColumnWidth(f),
      minWidth: o?.minWidth ?? (f.type === 'bool' ? undefined : f.type === 'tags' ? 160 : 110),
      ellipsis: f.type === 'string' ? { tooltip: true } : undefined,
      sorter: f.sort ? true : undefined,
      sortOrder: state.sort === f.name ? (state.order === 'asc' ? 'ascend' : 'descend') : false,
      render: (row: ResourceRow) =>
        o?.render
          ? o.render(row)
          : boolToggle
            ? h(NSwitch, { size: 'small', value: !!row[f.name], onUpdateValue: (v: boolean) => toggleBool(row, f.name, v) })
            : renderValue(f, row[f.name]),
    })
    pushExtrasAfter(f.name)
  }
  for (const x of extras.filter((e) => !e.after)) cols.push(toExtraColumn(x))
  cols.push({
    key: '__actions',
    title: '',
    width: canEdit.value ? 112 : 58,
    fixed: isMobile.value ? undefined : 'right',
    render: (row: ResourceRow) =>
      h('div', { class: 'flex items-center justify-end gap-1' }, [
        canEdit.value
          ? h(NButton, { size: 'small', quaternary: true, class: '!px-2', onClick: () => openEdit(row) }, () => t('common.edit'))
          : null,
        h(
          NDropdown,
          { trigger: 'click', options: actionMenu(row), placement: 'bottom-end', onSelect: (k: string) => onAction(row, k) },
          () => h(NButton, { size: 'small', quaternary: true, class: '!px-1.5', 'aria-label': t('common.more') }, { icon: () => h(Ellipsis, { size: 15 }) }),
        ),
      ]),
  })
  return cols
})

// the table scrolls sideways only when its columns really do not fit
const scrollX = computed(() =>
  Math.max(
    720,
    columns.value.reduce((sum, c) => {
      const col = c as { type?: string; width?: number | string; minWidth?: number | string }
      if (col.type === 'selection') return sum + 44
      return sum + (Number(col.width) || Number(col.minWidth) || 130)
    }, 0),
  ),
)

function onSorter(s: DataTableSortState | DataTableSortState[] | null) {
  const one = Array.isArray(s) ? s[0] : s
  if (!one || !one.order) {
    state.sort = ''
    state.order = ''
  } else {
    state.sort = String(one.columnKey)
    state.order = one.order === 'ascend' ? 'asc' : 'desc'
  }
  state.page = 1
  writeUrl()
  void load()
}

const pagination = computed(() => ({
  page: state.page,
  pageSize: state.pageSize,
  itemCount: total.value,
  showSizePicker: true,
  pageSizes: [20, 50, 100, 200],
  prefix: ({ itemCount }: { itemCount: number | undefined }) => t('common.total', { n: itemCount ?? 0 }),
  simple: isMobile.value,
}))

function onPage(p: number) {
  state.page = p
  writeUrl()
  void load()
}

function onPageSize(s: number) {
  state.pageSize = s
  state.page = 1
  writeUrl()
  void load()
}

const virtual = computed(() => state.pageSize >= 100)

// card view (when the page provides a card renderer)
const viewMode = useViewMode(`resource.${props.resource}`, props.overrides?.defaultView ?? 'list')
const cardView = computed(() => !!props.overrides?.card && viewMode.value === 'card')
const CardCell = (p: { row: ResourceRow }) => props.overrides?.card?.(p.row)

function toggleRowChecked(id: string, on: boolean) {
  if (on) {
    if (!checked.value.includes(id)) checked.value = [...checked.value, id]
  } else {
    checked.value = checked.value.filter((x) => x !== id)
  }
}

// phones: without a card renderer, each row becomes a compact block (title + actions, then a few labelled values)
// built from the same column definitions as the table, instead of a table that scrolls sideways
const phoneList = computed(() => isMobile.value && !cardView.value)
type PhoneCol = { type?: string; key?: string; title?: unknown; render?: (r: ResourceRow, i: number) => VNodeChild }
function PhoneRow(p: { row: ResourceRow }): VNodeChild {
  const cols = (columns.value as PhoneCol[]).filter((c) => c.type !== 'selection')
  const title = cols.find((c) => c.key === titleField.value)
  const actions = cols.find((c) => c.key === '__actions')
  const rest = cols.filter((c) => c !== title && c !== actions).slice(0, 6)
  const head = (c: PhoneCol) => (typeof c.title === 'function' ? (c.title as () => VNodeChild)() : String(c.title ?? ''))
  return h('div', { class: 'border-b border-line px-3 py-2.5 last:border-b-0' }, [
    h('div', { class: 'flex items-center gap-2' }, [
      batchActions.value.length > 0
        ? h(NCheckbox, {
            checked: checked.value.includes(p.row.id),
            'aria-label': rowLabel(p.row),
            onClick: (e: MouseEvent) => e.stopPropagation(),
            'onUpdate:checked': (v: boolean) => toggleRowChecked(p.row.id, v),
          })
        : null,
      h('div', { class: 'min-w-0 flex-1 text-[14px]' }, [title?.render ? title.render(p.row, 0) : rowLabel(p.row)]),
      actions?.render?.(p.row, 0) ?? null,
    ]),
    rest.length
      ? h(
          'dl',
          { class: 'mt-1.5 grid grid-cols-2 gap-x-3 gap-y-1.5 text-[12.5px]' },
          rest.map((c) =>
            h('div', { key: c.key, class: 'min-w-0' }, [
              h('dt', { class: 'text-[11.5px] text-ink-3' }, [head(c)]),
              h('dd', { class: 'min-w-0 truncate' }, [c.render ? c.render(p.row, 0) : String(p.row[c.key ?? ''] ?? '—')]),
            ]),
          ),
        )
      : null,
  ])
}

// ---------------------------------------------------------------------------
// lifecycle
// ---------------------------------------------------------------------------
// The list keeps itself current: a quiet reload every 30 s while the tab is
// visible (usePolling), not while a form is open, rows are selected or a load
// is already running.
usePolling(() => {
  if (!formShow.value && !checked.value.length && !loading.value) void load(true)
}, 30000)

async function initLoad() {
  clearPendingTimers()
  syncFilterDrafts({})
  state.filters = {}
  readBaseUrl()
  if (!hasExtraQueryParams()) {
    await Promise.all([loadMeta(), load(false, true)])
    if (!meta.value) {
      rows.value = []
      loading.value = false
      return
    }
    readFilterUrl()
  } else {
    await loadMeta()
    if (!meta.value) {
      loading.value = false
      return
    }
    readFilterUrl()
    await load()
  }
}

onMounted(async () => {
  await initLoad()
  if (!meta.value) return
  await openFromQuery()
})
onBeforeUnmount(clearPendingTimers)

watch(
  () => props.resource,
  async () => {
    meta.value = metaStore.peek(props.resource)
    rows.value = []
    checked.value = []
    loading.value = true
    await initLoad()
  },
)

watch(
  () => JSON.stringify(props.fixedQuery ?? {}),
  () => {
    state.page = 1
    void load()
  },
)

watch(
  () => route.query.open,
  (v) => {
    if (v) void openFromQuery()
  },
)

const pageTitle = computed(() => props.title ?? resourceLabel(props.resource))
const listPath = computed(() => `/api/v1/admin/${props.resource}`)
const forbidden = computed(() => !!meta.value && !canRead.value)
const emptyState = computed(() => !loading.value && !listError.value && rows.value.length === 0)
const hasHeaderActions = computed(
  () =>
    canCreate.value ||
    !!slots['header-extra'] ||
    (!!meta.value && (props.overrides?.toolbarActions ?? []).some((a) => !a.perm || auth.can(a.perm))),
)

defineExpose({ reload, openCreate, openEdit, ctx })
</script>

<template>
  <div class="flex min-w-0 flex-col">
    <PageHeader v-if="!embedded && (!inHub || hasHeaderActions)" :title="pageTitle">
      <slot name="header-extra" :ctx="ctx" />
      <template v-for="a in overrides?.toolbarActions ?? []" :key="a.key">
        <NButton
          v-if="meta && (!a.perm || auth.can(a.perm))"
          :type="a.primary ? 'primary' : 'default'"
          :secondary="!a.primary"
          @click="a.handler(ctx)"
        >
          <template v-if="a.icon" #icon><component :is="a.icon" :size="15" /></template>
          {{ a.label }}
        </NButton>
      </template>
      <NButton v-if="canCreate" type="primary" @click="openCreate()">
        <template #icon><Plus :size="16" /></template>
        {{ t('common.create') }}
      </NButton>
    </PageHeader>

    <AsyncState
      v-if="!meta"
      :loading="!metaError && !metaMissing"
      :error="metaError"
      :empty="metaMissing"
      :empty-title="t('state.unavailableTitle')"
      :empty-hint="t('state.resourceMissing', { name: resource })"
      @retry="loadMeta"
    />
    <AsyncState
      v-else-if="forbidden"
      :empty="true"
      :empty-title="t('state.forbiddenTitle')"
      :empty-hint="t('state.forbiddenHint', { perm: `${meta.perm}:read` })"
    />

    <template v-else>
      <div
        v-if="embedded && hasHeaderActions"
        class="mb-3 flex flex-wrap items-center justify-end gap-2"
      >
        <slot name="header-extra" :ctx="ctx" />
        <template v-for="a in overrides?.toolbarActions ?? []" :key="a.key">
          <NButton
            v-if="!a.perm || auth.can(a.perm)"
            size="small"
            :type="a.primary ? 'primary' : 'default'"
            :secondary="!a.primary"
            @click="a.handler(ctx)"
          >
            <template v-if="a.icon" #icon><component :is="a.icon" :size="14" /></template>
            {{ a.label }}
          </NButton>
        </template>
        <NButton v-if="canCreate" size="small" type="primary" @click="openCreate()">
          <template #icon><Plus :size="15" /></template>
          {{ t('common.create') }}
        </NButton>
      </div>

      <slot name="above-table" :ctx="ctx" />

      <div :class="cardView ? '' : 'm-panel overflow-hidden'">
        <!-- toolbar -->
        <div
          class="flex flex-wrap items-center gap-2.5 px-4 py-3"
          :class="cardView ? 'm-panel mb-4' : 'border-b border-line'"
        >
          <NInput
            v-if="searchable"
            :value="state.q"
            size="small"
            clearable
            :placeholder="t('common.searchPlaceholder')"
            style="width: 240px; max-width: 100%"
            @update:value="onSearch"
          >
            <template #prefix><Search :size="14" class="text-ink-3" /></template>
          </NInput>
          <template v-for="f in shownFilterFields" :key="f.name">
            <NSelect
              v-if="f.type === 'enum'"
              size="small"
              clearable
              :value="state.filters[f.name] ?? null"
              :placeholder="fieldLabel(f.name)"
              :options="(f.enum ?? []).filter((v) => v !== '').map((v) => ({ label: enumLabel(v, f.name), value: v }))"
              :consistent-menu-width="false"
              style="width: 140px"
              @update:value="(v: string | null) => setFilter(f.name, v)"
            />
            <NSelect
              v-else-if="f.type === 'bool'"
              size="small"
              clearable
              :value="state.filters[f.name] ?? null"
              :placeholder="fieldLabel(f.name)"
              :options="[
                { label: `${fieldLabel(f.name)}: ${t('common.yes')}`, value: 'true' },
                { label: `${fieldLabel(f.name)}: ${t('common.no')}`, value: 'false' },
              ]"
              :consistent-menu-width="false"
              style="width: 140px"
              @update:value="(v: string | null) => setFilter(f.name, v)"
            />
            <div v-else-if="(f.type === 'ref' || f.type === 'refs') && f.ref" style="width: 180px">
              <RefSelect
                :resource="f.ref"
                size="small"
                :model-value="state.filters[f.name] ?? null"
                :placeholder="fieldLabel(f.name)"
                @update:model-value="(v) => setFilter(f.name, (v as string | null) ?? null)"
              />
            </div>
            <NInput
              v-else
              size="small"
              clearable
              :value="filterDrafts[f.name] ?? ''"
              :placeholder="fieldLabel(f.name)"
              style="width: 140px"
              @update:value="(v: string) => onFilterDraft(f.name, v)"
              @keydown.enter="commitFilterDraft(f.name)"
              @blur="commitFilterDraft(f.name)"
              @clear="clearFilterDraft(f.name)"
            />
          </template>
          <NButton v-if="extraFilterCount && !activeExtraFilters" size="small" quaternary @click="moreFilters = !moreFilters">
            <template #icon><SlidersHorizontal :size="14" /></template>
            {{
              moreFilters ? t('resource.lessFilters') : t(isMobile ? 'resource.filters' : 'resource.moreFilters', { n: extraFilterCount })
            }}
          </NButton>
          <NButton v-if="hasActiveFilters" size="small" quaternary @click="clearFilters">
            <template #icon><X :size="14" /></template>
            {{ t('common.clearFilters') }}
          </NButton>
          <div class="ml-auto flex flex-wrap items-center gap-2">
            <template v-if="checked.length">
              <span class="text-[12.5px] text-ink-2">{{ t('common.selected', { n: checked.length }) }}</span>
              <NButton
                v-for="a in batchActions"
                :key="a"
                size="small"
                :type="a === 'delete' ? 'error' : 'default'"
                secondary
                :loading="batchRunning"
                @click="onBatch(a)"
              >
                <template v-if="a === 'update' || a === 'delete'" #icon>
                  <Trash2 v-if="a === 'delete'" :size="14" />
                  <Pencil v-else :size="14" />
                </template>
                {{ batchLabel(a) }}
              </NButton>
            </template>
            <ViewToggle v-if="overrides?.card" v-model="viewMode" />
          </div>
        </div>

        <AsyncState
          :class="cardView && ((loading && !rows.length) || !!listError || emptyState) ? 'm-panel' : ''"
          :loading="cardView || phoneList ? loading : loading && !rows.length"
          :overlay="rows.length > 0 && (cardView || phoneList)"
          :error="listError"
          :empty="emptyState"
          :empty-hint="hasActiveFilters ? '' : undefined"
          :path="listPath"
          @retry="reload"
        >
          <template #empty-actions>
            <NButton v-if="canCreate && !hasActiveFilters" size="small" type="primary" secondary class="mt-2" @click="openCreate()">
              <template #icon><Plus :size="15" /></template>
              {{ t('common.create') }}
            </NButton>
          </template>
          <div v-if="cardView">
            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
              <CardCell v-for="r in rows" :key="r.id" :row="r" />
            </div>
            <div class="mt-4 flex justify-end">
              <NPagination
                :page="state.page"
                :page-size="state.pageSize"
                :item-count="total"
                :page-sizes="[20, 50, 100, 200]"
                show-size-picker
                :simple="isMobile"
                :prefix="({ itemCount }: { itemCount: number | undefined }) => t('common.total', { n: itemCount ?? 0 })"
                @update:page="onPage"
                @update:page-size="onPageSize"
              />
            </div>
          </div>
          <div v-else-if="phoneList" class="pb-3">
            <div>
              <PhoneRow v-for="r in rows" :key="r.id" :row="r" />
            </div>
            <div class="mt-3 flex justify-end px-3">
              <NPagination
                :page="state.page"
                :page-size="state.pageSize"
                :item-count="total"
                :page-sizes="[20, 50, 100, 200]"
                show-size-picker
                :simple="isMobile"
                :prefix="({ itemCount }: { itemCount: number | undefined }) => t('common.total', { n: itemCount ?? 0 })"
                @update:page="onPage"
                @update:page-size="onPageSize"
              />
            </div>
          </div>
          <NDataTable
            v-else
            v-model:checked-row-keys="checked"
            :class="{ 'm-table-roomy': overrides?.roomy }"
            remote
            size="small"
            :bordered="false"
            :single-line="true"
            :columns="columns"
            :data="rows"
            :loading="loading"
            :row-key="(r: ResourceRow) => r.id"
            :pagination="pagination"
            :scroll-x="scrollX"
            :virtual-scroll="virtual"
            :max-height="virtual ? 'calc(100vh - 300px)' : undefined"
            @update:sorter="onSorter"
            @update:page="onPage"
            @update:page-size="onPageSize"
          />
        </AsyncState>
      </div>

      <ResourceForm
        v-if="formMounted"
        v-model:show="formShow"
        :resource="resource"
        :meta="meta"
        :mode="formMode"
        :row="formRow"
        :defaults="formDefaults"
        :overrides="overrides"
        :readonly="formMode === 'edit' && !canEdit"
        @saved="onSaved"
      />
      <ReferencesDrawer
        v-if="refsMounted"
        :id="refsRow?.id ?? null"
        v-model:show="refsShow"
        :resource="resource"
        :label="refsRow ? rowLabel(refsRow) : ''"
      />
      <AppDialog v-model:show="batchUpdateShow" :title="t('resource.batchUpdate')" :width="480">
        <div class="flex flex-col gap-3">
          <div class="text-[12.5px] text-ink-3">{{ t('common.selected', { n: checked.length }) }}</div>
          <div>
            <div class="mb-1 text-[13px]">{{ t('resource.batchUpdateField') }}</div>
            <NSelect
              :value="batchField"
              :options="batchEditable.map((f) => ({ label: fieldLabel(f.name), value: f.name }))"
              @update:value="onBatchFieldChange"
            />
          </div>
          <div v-if="batchUpdateShow && batchFieldMeta">
            <div class="mb-1 text-[13px]">{{ t('resource.batchUpdateValue') }}</div>
            <FieldInput v-model="batchValue" :field="batchFieldMeta" mode="edit" />
          </div>
        </div>
        <template #footer>
          <div class="flex justify-end gap-2">
            <NButton @click="batchUpdateShow = false">{{ t('common.cancel') }}</NButton>
            <NButton type="primary" :loading="batchRunning" :disabled="!batchField || batchValueInvalid" @click="submitBatchUpdate">
              {{ t('common.apply') }}
            </NButton>
          </div>
        </template>
      </AppDialog>
    </template>
  </div>
</template>
