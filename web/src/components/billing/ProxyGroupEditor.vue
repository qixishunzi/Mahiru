<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCollapseTransition, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import { ArrowDown, ArrowUp, ChevronRight, GripVertical, Plus, Trash2 } from '@lucide/vue'
import type { GroupFilter, ProxyGroupSpec } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import GroupFilterEditor from './GroupFilterEditor.vue'
import {
  GROUP_TYPES,
  LB_STRATEGIES,
  emptyGroup,
  filterIsSet,
  removeGroup,
  renameGroup,
  uniqueGroupName,
  usesHealthCheck,
  validateGroups,
} from './groups'
import { BUILTIN_TARGETS, moveItem } from './rules'

// Visual editor for ProxyGroupSpec[]. Renames propagate to other groups and
// to rule targets, so the editor works on both lists together.
const props = withDefaults(defineProps<{ groups: ProxyGroupSpec[]; rules: string[]; disabled?: boolean }>(), { disabled: false })
const emit = defineEmits<{ update: [{ groups: ProxyGroupSpec[]; rules: string[] }] }>()
const { t } = useI18n()

const open = ref<Set<number>>(new Set())
const nameDrafts = ref<Record<number, string>>({})
const dragFrom = ref<number | null>(null)
const dragOver = ref<number | null>(null)

const issues = computed(() => validateGroups(props.groups))
const issuesOf = (i: number) => issues.value.filter((x) => x.index === i)

function commit(groups: ProxyGroupSpec[], rules: string[] = props.rules) {
  emit('update', { groups, rules })
}

function patch(i: number, p: Partial<ProxyGroupSpec>) {
  commit(props.groups.map((g, j) => (j === i ? { ...g, ...p } : g)))
}

function toggle(i: number) {
  const s = new Set(open.value)
  if (s.has(i)) s.delete(i)
  else s.add(i)
  open.value = s
}

function add() {
  const g = emptyGroup(uniqueGroupName(props.groups, t('tpl.groups.newName')))
  commit([...props.groups, g])
  open.value = new Set([...open.value, props.groups.length])
}

function remove(i: number) {
  commit(removeGroup(props.groups, i))
  open.value = new Set([...open.value].filter((x) => x !== i).map((x) => (x > i ? x - 1 : x)))
}

function move(from: number, to: number) {
  if (to < 0 || to >= props.groups.length || from === to) return
  commit(moveItem(props.groups, from, to))
  const wasOpen = open.value.has(from)
  const next = new Set<number>()
  // remap expanded indexes after the move
  const order = moveItem(
    props.groups.map((_, i) => i),
    from,
    to,
  )
  order.forEach((oldIndex, newIndex) => {
    if (open.value.has(oldIndex)) next.add(newIndex)
  })
  if (wasOpen) next.add(to)
  open.value = next
}

/** Applies a typed name on blur; references follow unless the name collides. */
function commitName(i: number) {
  const draft = nameDrafts.value[i]
  if (draft === undefined) return
  const next = draft.trim()
  const old = props.groups[i]!.name
  delete nameDrafts.value[i]
  if (next === old) return
  const collides = props.groups.some((g, j) => j !== i && g.name === next)
  if (!next || collides || !old) {
    patch(i, { name: next })
    return
  }
  const r = renameGroup(props.groups, props.rules, old, next)
  commit(r.groups, r.rules)
}

function memberOptions(i: number) {
  const self = props.groups[i]!
  const names = new Set<string>([...BUILTIN_TARGETS, ...props.groups.filter((_, j) => j !== i).map((g) => g.name), ...(self.proxies ?? [])])
  return [...names].filter(Boolean).map((n) => ({ label: n, value: n }))
}

function summary(g: ProxyGroupSpec): string {
  const parts: string[] = []
  if (g.include_all) parts.push(t('tpl.groups.summaryAll'))
  if ((g.proxies ?? []).length) parts.push(t('tpl.groups.summary', { n: (g.proxies ?? []).length }))
  if (filterIsSet(g.filter)) parts.push(t('tpl.groups.summaryFilter'))
  return parts.join(' · ')
}

function onDrop(i: number) {
  if (dragFrom.value !== null) move(dragFrom.value, i)
  dragFrom.value = null
  dragOver.value = null
}

// Static template attributes containing "//" break vue-tsc codegen; bind from script.
const TEST_URL_PLACEHOLDER = 'https://www.gstatic.com/generate_204'
const lbOptions = LB_STRATEGIES.map((v) => ({ label: v, value: v }))
const allOpen = computed(() => props.groups.length > 0 && open.value.size === props.groups.length)
function toggleAll() {
  open.value = allOpen.value ? new Set() : new Set(props.groups.map((_, i) => i))
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <div class="flex items-center justify-between gap-2">
      <NButton v-if="groups.length" size="small" quaternary @click="toggleAll">
        {{ allOpen ? t('tpl.groups.collapseAll') : t('tpl.groups.expandAll') }}
      </NButton>
      <span v-else />
      <NButton size="small" type="primary" secondary :disabled="disabled" @click="add">
        <template #icon><Plus :size="15" /></template>
        {{ t('tpl.groups.add') }}
      </NButton>
    </div>

    <div v-if="!groups.length" class="rounded-md border border-dashed border-line px-4 py-10 text-center">
      <div class="text-[14px] font-medium">{{ t('tpl.groups.empty') }}</div>
      <div class="mt-1 text-[12.5px] text-ink-3">{{ t('tpl.groups.emptyHint') }}</div>
    </div>

    <div
      v-for="(g, i) in groups"
      :key="i"
      class="rounded-md border bg-surface transition-colors"
      :class="[
        issuesOf(i).some((x) => x.level === 'error') ? 'border-bad' : 'border-line',
        dragOver === i && dragFrom !== i ? 'ring-2 ring-brand-soft' : '',
      ]"
      @dragover.prevent="dragOver = i"
      @dragleave="dragOver = dragOver === i ? null : dragOver"
      @drop.prevent="onDrop(i)"
    >
      <div class="flex flex-wrap items-center gap-2 px-2 py-2">
        <span
          class="flex h-7 w-5 cursor-grab items-center justify-center text-ink-3"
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
          <GripVertical :size="15" />
        </span>
        <button
          type="button"
          class="flex h-7 w-6 items-center justify-center text-ink-3 hover:text-ink"
          :aria-expanded="open.has(i)"
          @click="toggle(i)"
        >
          <ChevronRight :size="15" class="transition-transform" :class="open.has(i) ? 'rotate-90' : ''" />
        </button>
        <NInput
          size="small"
          :value="nameDrafts[i] ?? g.name"
          :placeholder="t('tpl.groups.name')"
          :disabled="disabled"
          style="width: 200px"
          @update:value="(v: string) => (nameDrafts[i] = v)"
          @blur="commitName(i)"
          @keyup.enter="commitName(i)"
        />
        <NSelect
          size="small"
          :value="g.type"
          :options="GROUP_TYPES.map((v) => ({ label: `${enumLabel(v)} · ${v}`, value: v }))"
          :disabled="disabled"
          :consistent-menu-width="false"
          style="width: 190px"
          @update:value="(v: string) => patch(i, { type: v })"
        />
        <span class="min-w-0 flex-1 truncate text-[12px] text-ink-3">{{ summary(g) }}</span>
        <span
          v-for="x in issuesOf(i)"
          :key="x.code"
          class="rounded px-1.5 py-0.5 text-[11px]"
          :class="x.level === 'error' ? 'bg-bad-soft text-bad' : 'bg-warn-soft text-warn'"
        >
          {{ t(`tpl.groupIssue.${x.code}`) }}
        </span>
        <div class="flex items-center">
          <NButton size="tiny" quaternary :disabled="disabled || i === 0" :aria-label="t('tpl.groups.moveUp')" @click="move(i, i - 1)">
            <template #icon><ArrowUp :size="14" /></template>
          </NButton>
          <NButton
            size="tiny"
            quaternary
            :disabled="disabled || i === groups.length - 1"
            :aria-label="t('tpl.groups.moveDown')"
            @click="move(i, i + 1)"
          >
            <template #icon><ArrowDown :size="14" /></template>
          </NButton>
          <NButton size="tiny" quaternary type="error" :disabled="disabled" :aria-label="t('tpl.groups.remove')" @click="remove(i)">
            <template #icon><Trash2 :size="14" /></template>
          </NButton>
        </div>
      </div>

      <NCollapseTransition :show="open.has(i)">
        <div class="flex flex-col gap-4 border-t border-line px-4 py-3">
          <div>
            <div class="mb-1 text-[12.5px] text-ink-2">{{ t('tpl.groups.proxies') }}</div>
            <NSelect
              multiple
              filterable
              tag
              :value="g.proxies ?? []"
              :options="memberOptions(i)"
              :disabled="disabled"
              @update:value="(v: string[]) => patch(i, { proxies: v })"
            />
          </div>
          <div class="flex flex-wrap items-center gap-x-6 gap-y-2 text-[13px]">
            <span class="flex items-center gap-2">
              <NSwitch
                size="small"
                :value="!!g.include_all"
                :disabled="disabled"
                @update:value="(v: boolean) => patch(i, { include_all: v })"
              />
              {{ t('tpl.groups.includeAll') }}
            </span>
            <span class="flex items-center gap-2">
              <NSwitch size="small" :value="!!g.hidden" :disabled="disabled" @update:value="(v: boolean) => patch(i, { hidden: v })" />
              {{ t('tpl.groups.hidden') }}
            </span>
          </div>
          <div v-if="usesHealthCheck(g.type)" class="grid grid-cols-1 gap-3 md:grid-cols-3">
            <div class="flex flex-col gap-1 md:col-span-3">
              <span class="text-[12px] text-ink-3">{{ t('tpl.groups.url') }}</span>
              <NInput
                size="small"
                class="mono"
                :value="g.url ?? ''"
                :disabled="disabled"
                :placeholder="TEST_URL_PLACEHOLDER"
                @update:value="(v: string) => patch(i, { url: v || undefined })"
              />
            </div>
            <div class="flex flex-col gap-1">
              <span class="text-[12px] text-ink-3">{{ t('tpl.groups.interval') }}</span>
              <NInputNumber
                size="small"
                :value="g.interval_sec ?? null"
                :min="0"
                :precision="0"
                :disabled="disabled"
                @update:value="(v: number | null) => patch(i, { interval_sec: v ?? undefined })"
              />
            </div>
            <div v-if="g.type === 'url-test'" class="flex flex-col gap-1">
              <span class="text-[12px] text-ink-3">{{ t('tpl.groups.tolerance') }}</span>
              <NInputNumber
                size="small"
                :value="g.tolerance ?? null"
                :min="0"
                :precision="0"
                :disabled="disabled"
                @update:value="(v: number | null) => patch(i, { tolerance: v ?? undefined })"
              />
            </div>
            <div v-if="g.type === 'load-balance'" class="flex flex-col gap-1">
              <span class="text-[12px] text-ink-3">{{ t('tpl.groups.strategy') }}</span>
              <NSelect
                size="small"
                clearable
                :value="g.strategy || null"
                :options="lbOptions"
                :disabled="disabled"
                @update:value="(v: string | null) => patch(i, { strategy: v ?? undefined })"
              />
            </div>
          </div>
          <div>
            <div class="mb-1 text-[12.5px] text-ink-2">{{ t('tpl.groups.filter') }}</div>
            <GroupFilterEditor
              :model-value="g.filter"
              :disabled="disabled"
              @update:model-value="(f: GroupFilter) => patch(i, { filter: f })"
            />
          </div>
          <div class="flex flex-col gap-1">
            <span class="text-[12px] text-ink-3">{{ t('tpl.groups.icon') }}</span>
            <NInput
              size="small"
              class="mono"
              :value="g.icon ?? ''"
              :disabled="disabled"
              @update:value="(v: string) => patch(i, { icon: v || undefined })"
            />
          </div>
        </div>
      </NCollapseTransition>
    </div>
  </div>
</template>
