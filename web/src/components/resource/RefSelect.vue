<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect, type SelectOption } from 'naive-ui'
import { resourceApi } from '@/api/resources'
import type { ResourceRow } from '@/api/types'
import { displayName, useRefStore } from '@/stores/refs'
import { errorMessage } from '@/utils/labels'

// Remote select over any generic resource. Options come from
// GET /{resource}?q=…; selected ids are labelled through the ref cache.

const props = withDefaults(
  defineProps<{
    resource: string
    modelValue: string | string[] | null | undefined
    multiple?: boolean
    placeholder?: string
    /** Fixed list filters, e.g. { server_id: 'srv_x' }. */
    filters?: Record<string, string | number | boolean | undefined>
    disabled?: boolean
    clearable?: boolean
    size?: 'small' | 'medium'
    /** Custom label for an option row. */
    labelOf?: (row: ResourceRow) => string
    /** Hide some rows (e.g. the object being edited). */
    exclude?: string[]
  }>(),
  { multiple: false, clearable: true, size: 'medium' },
)
const emit = defineEmits<{ 'update:modelValue': [string | string[] | null]; pick: [ResourceRow | null] }>()
const { t } = useI18n()
const refs = useRefStore()

const rows = ref<ResourceRow[]>([])
const loading = ref(false)
const loadError = ref('')
let seq = 0
let loadedAt = 0
const STALE_MS = 30_000
let timer: ReturnType<typeof setTimeout> | null = null

onBeforeUnmount(() => {
  if (timer) clearTimeout(timer)
})

async function load(q = '') {
  const my = ++seq
  loading.value = true
  loadError.value = ''
  try {
    const r = await resourceApi.list(props.resource, { q, page_size: 50, ...(props.filters ?? {}) })
    if (my !== seq) return
    rows.value = r.items
    loadedAt = Date.now()
    refs.seed(props.resource, r.items)
  } catch (e) {
    if (my !== seq) return
    rows.value = []
    loadedAt = 0
    loadError.value = errorMessage(e)
  } finally {
    if (my === seq) loading.value = false
  }
}

function onSearch(q: string) {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => void load(q), 250)
}

const selectedIds = computed<string[]>(() => {
  const v = props.modelValue
  if (!v) return []
  return Array.isArray(v) ? v : [v]
})

watch(
  selectedIds,
  (ids) => {
    if (ids.length) refs.request(props.resource, ids)
  },
  { immediate: true },
)

watch(
  () => JSON.stringify(props.filters ?? {}),
  () => {
    if (rows.value.length || loadError.value) void load()
  },
)

const label = (r: ResourceRow) => (props.labelOf ? props.labelOf(r) : displayName(r) || r.id)

const options = computed<SelectOption[]>(() => {
  const seen = new Set<string>()
  const out: SelectOption[] = []
  for (const r of rows.value) {
    if (props.exclude?.includes(r.id)) continue
    seen.add(r.id)
    out.push({ label: label(r), value: r.id })
  }
  // keep selected values selectable even when not in the current page
  for (const id of selectedIds.value) {
    if (!seen.has(id)) out.push({ label: refs.label(props.resource, id), value: id })
  }
  return out
})

function onUpdate(v: string | string[] | null) {
  emit('update:modelValue', v)
  if (!props.multiple) emit('pick', rows.value.find((r) => r.id === v) ?? null)
}

function onFocus() {
  if (loading.value) return
  if (!rows.value.length || loadError.value || Date.now() - loadedAt > STALE_MS) {
    void load()
  }
}
</script>

<template>
  <NSelect
    :value="modelValue ?? (multiple ? [] : null)"
    :options="options"
    :multiple="multiple"
    :placeholder="placeholder ?? t('common.pickPlaceholder')"
    :loading="loading"
    :disabled="disabled"
    :clearable="clearable"
    :size="size"
    filterable
    remote
    max-tag-count="responsive"
    @search="onSearch"
    @focus="onFocus"
    @update:value="onUpdate"
  >
    <template v-if="loadError" #empty>
      <span class="text-[12px] text-ink-3">{{ loadError }}</span>
    </template>
  </NSelect>
</template>
