<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCheckbox, NInput, NPagination, NRadioButton, NRadioGroup, NSelect } from 'naive-ui'
import { ArrowDown, ArrowUp, GripVertical, Plus, Search, Trash2 } from '@lucide/vue'
import {
  BUILTIN_TARGETS,
  NO_RESOLVE_TYPES,
  RULE_TYPES,
  formatRule,
  moveItem,
  parseRule,
  splitRuleText,
  validateRules,
  type ParsedRule,
  type RuleIssue,
  type TemplateRule,
} from './rules'

// Editor for Clash classical rule lines (TYPE,payload,target[,no-resolve]).
// The builder and the text mode edit the same string list.
const props = withDefaults(defineProps<{ modelValue: string[]; targets: string[]; ruleSetNames?: string[]; disabled?: boolean }>(), {
  ruleSetNames: () => [],
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [string[]] }>()
const { t } = useI18n()

const PAGE_SIZE = 50
const EMPTY_ISSUES: RuleIssue[] = []

const mode = ref<'builder' | 'raw'>('builder')
const rawText = ref('')
const dragFrom = ref<number | null>(null)
const dragOver = ref<number | null>(null)
const search = ref('')
const onlyIssues = ref(false)
const page = ref(1)

const rows = computed<ParsedRule[]>(() => props.modelValue.map((line) => parseRule(line)))
const targetSet = computed(() => new Set(props.targets))
const issues = computed(() => validateRules(props.modelValue, targetSet.value))

/** Precomputed O(1) lookup map so rendering N rows never scans issues O(N^2). */
const issuesByRow = computed(() => {
  const m = new Map<number, RuleIssue[]>()
  for (const x of issues.value) {
    if (x.index < 0) continue
    const bucket = m.get(x.index)
    if (bucket) bucket.push(x)
    else m.set(x.index, [x])
  }
  return m
})
const rowIssues = (i: number): RuleIssue[] => issuesByRow.value.get(i) ?? EMPTY_ISSUES
const globalIssues = computed(() => issues.value.filter((x) => x.index < 0))

interface IndexedRuleRow {
  index: number
  row: ParsedRule
}

const filteredRows = computed<IndexedRuleRow[]>(() => {
  const q = search.value.trim().toLowerCase()
  const needleLine = q.startsWith('#') ? Number(q.slice(1)) : NaN
  const filterByIssues = onlyIssues.value
  const map = issuesByRow.value
  const out: IndexedRuleRow[] = []
  rows.value.forEach((row, index) => {
    if (filterByIssues && !map.has(index)) return
    if (q) {
      if (Number.isInteger(needleLine) && needleLine > 0) {
        if (index + 1 !== needleLine) return
      } else {
        const hay = `${index + 1} ${row.raw}`.toLowerCase()
        if (!hay.includes(q)) return
      }
    }
    out.push({ index, row })
  })
  return out
})

const pageCount = computed(() => Math.max(1, Math.ceil(filteredRows.value.length / PAGE_SIZE)))
const safePage = computed(() => Math.min(Math.max(1, page.value), pageCount.value))
const visibleRows = computed<IndexedRuleRow[]>(() => {
  const start = (safePage.value - 1) * PAGE_SIZE
  return filteredRows.value.slice(start, start + PAGE_SIZE)
})
const showingFrom = computed(() => (filteredRows.value.length === 0 ? 0 : (safePage.value - 1) * PAGE_SIZE + 1))
const showingTo = computed(() => Math.min(filteredRows.value.length, safePage.value * PAGE_SIZE))

watch([search, onlyIssues], () => {
  page.value = 1
})

const targetOptions = computed(() => {
  const names = new Set<string>([...BUILTIN_TARGETS, ...props.targets])
  return [...names].filter(Boolean).map((n) => ({ label: n, value: n }))
})
const typeOptions = RULE_TYPES.map((v) => ({ label: v, value: v }))
const ruleSetOptions = computed(() => props.ruleSetNames.map((n) => ({ label: n, value: n })))

function setMode(m: 'builder' | 'raw') {
  if (m === 'raw') rawText.value = props.modelValue.join('\n')
  mode.value = m
}

function onRaw(text: string) {
  rawText.value = text
  emit('update:modelValue', splitRuleText(text))
}

function update(i: number, patch: Partial<TemplateRule>) {
  const cur = rows.value[i]?.rule ?? { type: 'DOMAIN-SUFFIX', payload: '', target: '', noResolve: false }
  const next = { ...cur, ...patch }
  if (patch.payload !== undefined) next.payload = patch.payload.replace(/,/g, '').trim()
  const lines = [...props.modelValue]
  lines[i] = formatRule(next)
  emit('update:modelValue', lines)
}

function remove(i: number) {
  emit(
    'update:modelValue',
    props.modelValue.filter((_, j) => j !== i),
  )
}

function move(from: number, to: number) {
  if (to < 0 || to >= props.modelValue.length) return
  emit('update:modelValue', moveItem(props.modelValue, from, to))
}

/** New rules go before the MATCH fallback so it stays last. */
function add() {
  const fallback = props.targets[0] ?? 'DIRECT'
  const line = formatRule({ type: 'DOMAIN-SUFFIX', payload: 'example.com', target: fallback, noResolve: false })
  const lines = [...props.modelValue]
  const matchAt = lines.findIndex((l) => parseRule(l).rule?.type === 'MATCH')
  const insertAt = matchAt >= 0 ? matchAt : lines.length
  if (matchAt >= 0) lines.splice(matchAt, 0, line)
  else lines.push(line)
  search.value = ''
  onlyIssues.value = false
  page.value = Math.floor(insertAt / PAGE_SIZE) + 1
  emit('update:modelValue', lines)
}

function onDrop(i: number) {
  if (dragFrom.value !== null) move(dragFrom.value, i)
  dragFrom.value = null
  dragOver.value = null
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <NRadioGroup :value="mode" size="small" @update:value="setMode">
        <NRadioButton value="builder">{{ t('tpl.rules.builder') }}</NRadioButton>
        <NRadioButton value="raw">{{ t('tpl.rules.raw') }}</NRadioButton>
      </NRadioGroup>
      <div class="flex flex-wrap items-center gap-3 text-[12px] text-ink-3">
        <span class="num">{{ t('tpl.rules.count', { n: modelValue.length }) }}</span>
        <span v-if="issues.length" class="num" :class="issues.some((x) => x.level === 'error') ? 'text-bad' : 'text-warn'">
          {{ t('tpl.rules.issues', { n: issues.length }) }}
        </span>
        <NButton v-if="mode === 'builder'" size="small" type="primary" secondary :disabled="disabled" @click="add">
          <template #icon><Plus :size="15" /></template>
          {{ t('tpl.rules.add') }}
        </NButton>
      </div>
    </div>

    <template v-if="mode === 'raw'">
      <NInput
        type="textarea"
        class="mono"
        :value="rawText"
        :autosize="{ minRows: 10, maxRows: 30 }"
        :disabled="disabled"
        :input-props="{ spellcheck: false }"
        @update:value="onRaw"
      />
      <p class="m-0 text-[12px] text-ink-3">{{ t('tpl.rules.rawHint') }}</p>
      <ul v-if="issues.length" class="m-0 flex max-h-[240px] list-none flex-col gap-0.5 overflow-y-auto p-0 text-[12px]">
        <li v-for="(x, k) in issues" :key="k" :class="x.level === 'error' ? 'text-bad' : 'text-warn'">
          <span v-if="x.index >= 0" class="mono">#{{ x.index + 1 }} {{ modelValue[x.index] }} · </span>{{ t(`tpl.ruleIssue.${x.code}`) }}
        </li>
      </ul>
    </template>

    <template v-else>
      <div v-if="!modelValue.length" class="rounded-md border border-dashed border-line px-4 py-8 text-center text-[13px] text-ink-3">
        {{ t('tpl.rules.empty') }}
      </div>
      <template v-else>
        <div v-if="modelValue.length > 10 || search || onlyIssues || issuesByRow.size > 0" class="flex flex-wrap items-center justify-between gap-2">
          <NInput
            v-model:value="search"
            size="small"
            clearable
            class="max-w-[320px]"
            :placeholder="t('tpl.rules.search')"
          >
            <template #prefix><Search :size="14" class="text-ink-3" /></template>
          </NInput>
          <div class="flex flex-wrap items-center gap-3 text-[12px] text-ink-3">
            <NCheckbox v-if="issuesByRow.size > 0 || onlyIssues" v-model:checked="onlyIssues" size="small">
              {{ t('tpl.rules.onlyIssues') }}
            </NCheckbox>
            <span v-if="filteredRows.length > PAGE_SIZE || search || onlyIssues" class="num">
              {{ t('tpl.rules.showing', { from: showingFrom, to: showingTo, total: filteredRows.length }) }}
            </span>
          </div>
        </div>

        <div v-if="!filteredRows.length" class="rounded-md border border-dashed border-line px-4 py-6 text-center text-[13px] text-ink-3">
          {{ t('tpl.rules.noMatch') }}
        </div>
        <div v-else class="overflow-x-auto rounded-md border border-line">
          <div class="min-w-[720px]">
            <div
              class="grid grid-cols-[28px_42px_170px_1fr_180px_84px_92px] items-center gap-2 border-b border-line bg-surface-2 px-2 py-1.5 text-[12px] text-ink-3"
            >
              <span />
              <span>#</span>
              <span>{{ t('tpl.rules.type') }}</span>
              <span>{{ t('tpl.rules.payload') }}</span>
              <span>{{ t('tpl.rules.target') }}</span>
              <span>{{ t('tpl.rules.noResolve') }}</span>
              <span />
            </div>
            <div
              v-for="{ row, index: i } in visibleRows"
              :key="i"
              class="border-b border-line px-2 py-1.5 last:border-b-0"
              :class="dragOver === i && dragFrom !== i ? 'bg-brand-softer' : ''"
              @dragover.prevent="dragOver = i"
              @drop.prevent="onDrop(i)"
            >
              <div class="grid grid-cols-[28px_42px_170px_1fr_180px_84px_92px] items-center gap-2">
                <span
                  class="flex cursor-grab items-center justify-center text-ink-3"
                  :draggable="!disabled"
                  :aria-label="t('common.dragToReorder')"
                  @dragstart="dragFrom = i"
                  @dragend="
                    () => {
                      dragFrom = null
                      dragOver = null
                    }
                  "
                >
                  <GripVertical :size="14" />
                </span>
                <span class="num text-[12px] text-ink-3">{{ i + 1 }}</span>
                <NSelect
                  size="small"
                  filterable
                  :value="row.rule?.type ?? null"
                  :options="typeOptions"
                  :disabled="disabled"
                  @update:value="
                    (v: string) => update(i, { type: v, noResolve: NO_RESOLVE_TYPES.has(v) ? (row.rule?.noResolve ?? false) : false })
                  "
                />
                <NSelect
                  v-if="row.rule?.type === 'RULE-SET' && ruleSetOptions.length"
                  size="small"
                  filterable
                  tag
                  :value="row.rule.payload || null"
                  :options="ruleSetOptions"
                  :disabled="disabled"
                  @update:value="(v: string) => update(i, { payload: v })"
                />
                <NInput
                  v-else-if="row.rule?.type !== 'MATCH'"
                  size="small"
                  class="mono"
                  :value="row.rule?.payload ?? ''"
                  :disabled="disabled"
                  @update:value="(v: string) => update(i, { payload: v })"
                />
                <span v-else class="text-[12px] text-ink-3">—</span>
                <NSelect
                  size="small"
                  filterable
                  tag
                  :value="row.rule?.target || null"
                  :options="targetOptions"
                  :disabled="disabled"
                  @update:value="(v: string) => update(i, { target: v })"
                />
                <span class="flex justify-center">
                  <NCheckbox
                    v-if="row.rule && NO_RESOLVE_TYPES.has(row.rule.type)"
                    :checked="row.rule.noResolve"
                    :disabled="disabled"
                    @update:checked="(v: boolean) => update(i, { noResolve: v })"
                  />
                </span>
                <span class="flex items-center justify-end">
                  <NButton
                    size="tiny"
                    quaternary
                    :disabled="disabled || i === 0"
                    :aria-label="t('tpl.groups.moveUp')"
                    @click="move(i, i - 1)"
                  >
                    <template #icon><ArrowUp :size="13" /></template>
                  </NButton>
                  <NButton
                    size="tiny"
                    quaternary
                    :disabled="disabled || i === rows.length - 1"
                    :aria-label="t('tpl.groups.moveDown')"
                    @click="move(i, i + 1)"
                  >
                    <template #icon><ArrowDown :size="13" /></template>
                  </NButton>
                  <NButton size="tiny" quaternary type="error" :disabled="disabled" :aria-label="t('common.delete')" @click="remove(i)">
                    <template #icon><Trash2 :size="13" /></template>
                  </NButton>
                </span>
              </div>
              <div v-if="rowIssues(i).length" class="mt-1 pl-[78px] text-[11.5px]">
                <span v-for="x in rowIssues(i)" :key="x.code" class="mr-3" :class="x.level === 'error' ? 'text-bad' : 'text-warn'">
                  {{ t(`tpl.ruleIssue.${x.code}`) }}
                </span>
              </div>
            </div>
          </div>
        </div>

        <div v-if="pageCount > 1" class="flex items-center justify-end">
          <NPagination :page="safePage" :page-count="pageCount" size="small" @update:page="(p: number) => (page = p)" />
        </div>
      </template>
      <p v-for="x in globalIssues" :key="x.code" class="m-0 text-[12px] text-warn">{{ t(`tpl.ruleIssue.${x.code}`) }}</p>
    </template>
  </div>
</template>
