<script setup lang="ts">
import { ref, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NPopover, NSwitch } from 'naive-ui'
import { ChevronDown, ChevronUp, GripVertical, Pencil, Trash2, TriangleAlert } from '@lucide/vue'
import type { RoutingIssue, RoutingRule } from '@/api/types'
import { useBreakpoint } from '@/composables/useBreakpoint'
import RouteMatchChips from './RouteMatchChips.vue'
import RouteActionSummary from './RouteActionSummary.vue'
import { moveItem } from './routingModel'

const props = defineProps<{
  rules: RoutingRule[]
  issues: Map<string, RoutingIssue[]>
  highlightId: string | null
  canWrite: boolean
  busy: boolean
}>()
const emit = defineEmits<{
  reorder: [ids: string[]]
  edit: [RoutingRule]
  remove: [RoutingRule]
  toggle: [RoutingRule, boolean]
  focus: [string]
}>()
const { t, te } = useI18n()
const kindLabel = (k: string) => (te(`route.issueKind.${k}`) ? t(`route.issueKind.${k}`) : k)
const { isMobile } = useBreakpoint()

const dragFrom = ref<number | null>(null)
const dragOver = ref<{ index: number; after: boolean } | null>(null)
// plain object: element refs must not be reactive (they change on every render)
const rowEls: Record<string, HTMLElement | null> = {}

function onDragStart(e: DragEvent, i: number) {
  if (!props.canWrite || props.busy) return
  dragFrom.value = i
  if (e.dataTransfer) {
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/plain', props.rules[i]?.id ?? '')
  }
}

function onDragOver(e: DragEvent, i: number) {
  if (dragFrom.value === null) return
  e.preventDefault()
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
  const el = e.currentTarget as HTMLElement
  const r = el.getBoundingClientRect()
  dragOver.value = { index: i, after: e.clientY > r.top + r.height / 2 }
}

function onDrop(e: DragEvent) {
  e.preventDefault()
  const from = dragFrom.value
  const over = dragOver.value
  dragFrom.value = null
  dragOver.value = null
  if (from === null || !over) return
  let to = over.after ? over.index + 1 : over.index
  if (from < to) to -= 1
  if (to === from) return
  emit(
    'reorder',
    moveItem(props.rules, from, to).map((r) => r.id),
  )
}

function onDragEnd() {
  dragFrom.value = null
  dragOver.value = null
}

function move(i: number, delta: number) {
  const to = i + delta
  if (to < 0 || to >= props.rules.length) return
  emit(
    'reorder',
    moveItem(props.rules, i, to).map((r) => r.id),
  )
}

function nameOf(id: string | undefined): string {
  return props.rules.find((r) => r.id === id)?.name || id || ''
}

function worst(list: RoutingIssue[]): 'bad' | 'warn' {
  return list.some((i) => i.kind === 'conflict' || i.kind === 'invalid' || i.kind === 'loop') ? 'bad' : 'warn'
}

watch(
  () => props.highlightId,
  async (id) => {
    if (!id) return
    await nextTick()
    rowEls[id]?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  },
  { immediate: true },
)
</script>

<template>
  <!-- phones: one block per rule (no sideways-scrolling table); order changes with the arrows -->
  <ul v-if="isMobile" class="m-0 list-none p-0">
    <li
      v-for="(r, i) in rules"
      :key="r.id"
      :ref="(el) => (rowEls[r.id] = el as HTMLElement | null)"
      class="flex flex-col gap-1.5 border-b border-line px-3 py-2.5 last:border-b-0"
      :class="{ 'm-row--hl': highlightId === r.id, 'opacity-60': !r.enabled }"
    >
      <div class="flex items-center gap-2">
        <span class="num w-5 flex-none text-right text-[12px] text-ink-3">{{ i + 1 }}</span>
        <a href="#" class="m-link min-w-0 flex-1 truncate font-medium" @click.prevent="emit('edit', r)">{{ r.name || r.id }}</a>
        <TriangleAlert
          v-if="issues.get(r.id)?.length"
          :size="14"
          class="flex-none"
          :class="worst(issues.get(r.id)!) === 'bad' ? 'text-bad' : 'text-warn'"
        />
        <NSwitch size="small" :value="r.enabled" :disabled="!canWrite || busy" @update:value="(v: boolean) => emit('toggle', r, v)" />
      </div>
      <div class="pl-7"><RouteMatchChips :match="r.match" /></div>
      <div class="flex items-center gap-1 pl-7 text-[12.5px]">
        <RouteActionSummary :action="r.action" />
        <span class="ml-auto flex items-center gap-0.5">
          <template v-if="canWrite">
            <NButton size="tiny" quaternary :disabled="busy || i === 0" :aria-label="t('route.moveUp')" @click="move(i, -1)">
              <template #icon><ChevronUp :size="14" /></template>
            </NButton>
            <NButton
              size="tiny"
              quaternary
              :disabled="busy || i === rules.length - 1"
              :aria-label="t('route.moveDown')"
              @click="move(i, 1)"
            >
              <template #icon><ChevronDown :size="14" /></template>
            </NButton>
            <NButton size="tiny" quaternary :aria-label="t('common.delete')" @click="emit('remove', r)">
              <template #icon><Trash2 :size="13" /></template>
            </NButton>
          </template>
        </span>
      </div>
    </li>
  </ul>
  <div v-else class="overflow-x-auto">
    <table class="m-rules w-full min-w-[820px] border-collapse text-[13px]">
      <thead>
        <tr>
          <th class="w-8" />
          <th class="w-10 text-right">#</th>
          <th class="min-w-[180px]">{{ t('route.name') }}</th>
          <th>{{ t('route.matchTitle') }}</th>
          <th class="min-w-[180px]">{{ t('route.actionTitle') }}</th>
          <th class="w-20">{{ t('route.enabled') }}</th>
          <th class="w-28" />
        </tr>
      </thead>
      <tbody @dragend="onDragEnd">
        <tr
          v-for="(r, i) in rules"
          :key="r.id"
          :ref="(el) => (rowEls[r.id] = el as HTMLElement | null)"
          :class="[
            {
              'm-row--hl': highlightId === r.id,
              'm-row--off': !r.enabled,
              'm-row--drag': dragFrom === i,
              'm-row--over-before': dragOver?.index === i && !dragOver.after,
              'm-row--over-after': dragOver?.index === i && dragOver.after,
            },
            issues.get(r.id)?.length ? `m-row--${worst(issues.get(r.id)!)}` : '',
          ]"
          :draggable="canWrite && !busy"
          @dragstart="onDragStart($event, i)"
          @dragover="onDragOver($event, i)"
          @drop="onDrop"
        >
          <td class="text-ink-3">
            <GripVertical v-if="canWrite" :size="15" class="cursor-grab" :aria-label="t('route.dragHint')" />
          </td>
          <td class="num text-right text-ink-3">{{ i + 1 }}</td>
          <td>
            <div class="flex min-w-0 items-center gap-1.5">
              <a href="#" class="m-link truncate font-medium" @click.prevent="emit('edit', r)">{{ r.name || r.id }}</a>
              <NPopover v-if="issues.get(r.id)?.length" trigger="hover" placement="bottom-start" style="max-width: 360px">
                <template #trigger>
                  <TriangleAlert :size="14" class="flex-none" :class="worst(issues.get(r.id)!) === 'bad' ? 'text-bad' : 'text-warn'" />
                </template>
                <div class="flex flex-col gap-2 text-[12.5px]">
                  <div v-for="(iss, k) in issues.get(r.id)" :key="k">
                    <div class="font-medium">{{ kindLabel(iss.kind) }}</div>
                    <div class="text-ink-2">
                      {{ iss.kind === 'overlap' && iss.other_rule_id ? t('route.overlapHint', { name: nameOf(iss.other_rule_id) }) : iss.message }}
                    </div>
                    <a v-if="iss.other_rule_id" href="#" class="m-link text-[12px]" @click.prevent="emit('focus', iss.other_rule_id)">
                      {{ t('route.otherRule', { name: nameOf(iss.other_rule_id) }) }}
                    </a>
                  </div>
                </div>
              </NPopover>
            </div>
            <div v-if="r.group_name" class="truncate text-[11.5px] text-ink-3">{{ r.group_name }}</div>
          </td>
          <td><RouteMatchChips :match="r.match" /></td>
          <td><RouteActionSummary :action="r.action" /></td>
          <td>
            <NSwitch size="small" :value="r.enabled" :disabled="!canWrite || busy" @update:value="(v: boolean) => emit('toggle', r, v)" />
          </td>
          <td>
            <div class="flex items-center justify-end gap-0.5">
              <template v-if="canWrite">
                <NButton size="tiny" quaternary :disabled="busy || i === 0" :aria-label="t('route.moveUp')" @click="move(i, -1)">
                  <template #icon><ChevronUp :size="14" /></template>
                </NButton>
                <NButton
                  size="tiny"
                  quaternary
                  :disabled="busy || i === rules.length - 1"
                  :aria-label="t('route.moveDown')"
                  @click="move(i, 1)"
                >
                  <template #icon><ChevronDown :size="14" /></template>
                </NButton>
              </template>
              <NButton size="tiny" quaternary :aria-label="t('common.edit')" @click="emit('edit', r)">
                <template #icon><Pencil :size="13" /></template>
              </NButton>
              <NButton v-if="canWrite" size="tiny" quaternary :aria-label="t('common.delete')" @click="emit('remove', r)">
                <template #icon><Trash2 :size="13" /></template>
              </NButton>
            </div>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.m-rules th {
  text-align: left;
  font-weight: 500;
  font-size: 12px;
  color: var(--m-text-2);
  background: var(--m-surface-2);
  padding: 8px 10px;
  border-bottom: 1px solid var(--m-border);
  white-space: nowrap;
}
.m-rules td {
  padding: 8px 10px;
  border-bottom: 1px solid var(--m-border);
  vertical-align: middle;
}
.m-rules tbody tr {
  background: var(--m-surface);
  transition: background 0.12s ease;
}
.m-rules tbody tr:hover {
  background: var(--m-brand-softer);
}
.m-row--hl {
  background: var(--m-brand-soft) !important;
}
.m-row--off td {
  color: var(--m-text-3);
}
.m-row--drag {
  opacity: 0.45;
}
.m-row--over-before td {
  box-shadow: inset 0 2px 0 var(--m-brand);
}
.m-row--over-after td {
  box-shadow: inset 0 -2px 0 var(--m-brand);
}
.m-row--warn td:first-child {
  box-shadow: inset 3px 0 0 var(--m-warning);
}
.m-row--bad td:first-child {
  box-shadow: inset 3px 0 0 var(--m-danger);
}
</style>
