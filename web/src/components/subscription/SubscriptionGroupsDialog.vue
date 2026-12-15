<script setup lang="ts">
import { computed, h, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDropdown, NInput, NSwitch, type DropdownOption } from 'naive-ui'
import { ArrowDownUp, Check, EyeOff, GripVertical, ListMinus, ListPlus, Plus, Repeat, Search, X } from '@lucide/vue'
import type { SubConfigApi, SubGroup } from '@/api/subconfig'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'

// 编辑节点 (after miaomiaowux): the proxy groups of the subscription's config
// as columns. Nodes and groups are dragged (mouse or finger, by their grip)
// from the node panel onto a group, members are dragged to reorder or move
// them, groups by their handle; dropping on 添加到所有代理组 / 从所有代理组移除
// adds to or removes from every group. 全部节点 (include-all) takes every
// node, new ones too. The node panel stays in view: on the right on wide
// screens, pinned on top on narrow ones.
const props = defineProps<{ api: SubConfigApi; subscriptionId: string | null; name: string }>()
const show = defineModel<boolean>('show', { required: true })
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()
const { isTablet } = useBreakpoint()
const narrow = isTablet // the node panel goes on top below 1100px

interface EditGroup extends SubGroup {
  key: number
  /** the name it had when loaded (renames reach the rules) */
  orig?: string
}
const groups = ref<EditGroup[]>([])
const nodes = ref<string[]>([])
const loading = ref(false)
const saving = ref(false)
let seq = 0

watch(show, async (v) => {
  if (!v || !props.subscriptionId) return
  loading.value = true
  groups.value = []
  try {
    const r = await props.api.groups(props.subscriptionId)
    groups.value = r.groups.map((g) => ({ ...g, proxies: [...g.proxies], key: ++seq, orig: g.name }))
    nodes.value = r.nodes
  } catch (e) {
    reportError(e)
    show.value = false
  } finally {
    loading.value = false
  }
})

const TYPES = ['select', 'url-test', 'fallback', 'load-balance']
const BUILTIN = ['DIRECT', 'REJECT']
// groups per row: 2–6 on wide screens, 1–3 on narrow ones (remembered)
const colsWide = ref(Number(localStorage.getItem('mahiru.groups.cols')) || 4)
const colsNarrow = ref(Number(localStorage.getItem('mahiru.groups.cols.narrow')) || 2)
const cols = computed({
  get: () => (narrow.value ? colsNarrow.value : colsWide.value),
  set: (v: number) => {
    if (narrow.value) {
      colsNarrow.value = v
      localStorage.setItem('mahiru.groups.cols.narrow', String(v))
    } else {
      colsWide.value = v
      localStorage.setItem('mahiru.groups.cols', String(v))
    }
  },
})
const colChoices = computed(() => (narrow.value ? [1, 2, 3] : [2, 3, 4, 5, 6]))

// ---- members ----
/** What a group shows: its own members, then (全部节点) the nodes it takes by itself. */
function members(g: EditGroup): { name: string; auto: boolean }[] {
  const own = g.proxies.map((name) => ({ name, auto: false }))
  if (!g.include_all) return own
  return [...own, ...nodes.value.filter((n) => !g.proxies.includes(n)).map((name) => ({ name, auto: true }))]
}
const has = (g: EditGroup, name: string) => members(g).some((m) => m.name === name)
function add(g: EditGroup, name: string, at?: number) {
  if (!name || name === g.name || has(g, name)) return
  if (at === undefined || at > g.proxies.length) g.proxies.push(name)
  else g.proxies.splice(at, 0, name)
}
function remove(g: EditGroup, name: string) {
  if (g.include_all && !g.proxies.includes(name) && nodes.value.includes(name)) {
    // one node out of 全部节点: the group lists the others by name instead
    g.include_all = false
    g.proxies = [...g.proxies, ...nodes.value.filter((n) => n !== name && !g.proxies.includes(n))]
    return
  }
  g.proxies = g.proxies.filter((p) => p !== name)
}
function sortMembers(g: EditGroup) {
  // other groups and DIRECT / REJECT first, then the nodes by name
  const rank = (p: string) => (nodes.value.includes(p) ? 1 : 0)
  g.proxies = [...g.proxies].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b, 'zh-CN'))
}
function cycleType(g: EditGroup) {
  g.type = TYPES[(TYPES.indexOf(g.type) + 1) % TYPES.length] ?? 'select'
}

// ---- groups ----
const renaming = ref<number | null>(null)
const renameDraft = ref('')
async function startRename(g: EditGroup) {
  renaming.value = g.key
  renameDraft.value = g.name
  await nextTick()
  document.querySelector<HTMLInputElement>(`[data-rename="${g.key}"] input`)?.focus()
}
function commitRename(g: EditGroup) {
  const next = renameDraft.value.trim()
  renaming.value = null
  if (!next || next === g.name || groups.value.some((x) => x.name === next)) return
  const old = g.name
  g.name = next
  for (const x of groups.value) x.proxies = x.proxies.map((p) => (p === old ? next : p))
}
async function addGroup() {
  let n = 1
  while (groups.value.some((g) => g.name === `${t('subcfg.newGroup')} ${n}`)) n++
  const g: EditGroup = { key: ++seq, name: `${t('subcfg.newGroup')} ${n}`, type: 'select', proxies: [], include_all: false }
  groups.value.push(g)
  await startRename(g)
}
function dropGroup(i: number) {
  const name = groups.value[i]?.name
  groups.value.splice(i, 1)
  for (const g of groups.value) g.proxies = g.proxies.filter((p) => p !== name)
}

// ---- the node panel ----
const query = ref('')
const hideAdded = ref(true)
const inSomeGroup = (n: string) => groups.value.some((g) => has(g, n))
const available = computed(() => {
  const q = query.value.trim().toLowerCase()
  return nodes.value.filter((n) => (!q || n.toLowerCase().includes(q)) && !(hideAdded.value && inSomeGroup(n)))
})
const specials = computed(() => [...groups.value.map((g) => g.name), ...BUILTIN])
function toAll(names: string[], on: boolean) {
  for (const g of groups.value) for (const n of names) (on ? add : remove)(g, n)
}
const nodeMenu = computed<DropdownOption[]>(() => [
  { key: 'addAll', label: t('subcfg.addToAll'), icon: () => h(ListPlus, { size: 15 }) },
  { key: 'removeAll', label: t('subcfg.removeFromAll'), icon: () => h(ListMinus, { size: 15 }) },
])

// ---- dragging (pointer events: mouse and touch alike) ----
// Drop targets carry data-drop: "g:<key>" (a group), "m:<key>:<index>" (in
// front of a member; -1 for one 全部节点 brings), "all" / "none" (the zones).
type Drag =
  | { kind: 'names'; names: string[] }
  | { kind: 'member'; from: number; name: string }
  | { kind: 'group'; key: number }
const drag = ref<Drag | null>(null)
const over = ref<string | null>(null)
const ghost = ref<{ x: number; y: number; label: string } | null>(null)
let pending: { d: Drag; x: number; y: number; label: string } | null = null
let scroller: HTMLElement | null = null
let pointerY = 0
let raf = 0

function scrollParent(el: Element | null): HTMLElement | null {
  for (let p = el?.parentElement; p; p = p.parentElement) {
    const oy = getComputedStyle(p).overflowY
    if ((oy === 'auto' || oy === 'scroll') && p.scrollHeight > p.clientHeight) return p
  }
  return null
}
function press(e: PointerEvent, d: Drag, label: string) {
  if (e.button !== 0) return
  pending = { d, x: e.clientX, y: e.clientY, label }
  scroller = scrollParent(gridEl.value)
  window.addEventListener('pointermove', move, { passive: false })
  window.addEventListener('pointerup', up)
  window.addEventListener('pointercancel', stop)
}
function move(e: PointerEvent) {
  if (!pending) return
  if (!drag.value) {
    if (Math.hypot(e.clientX - pending.x, e.clientY - pending.y) < 6) return
    drag.value = pending.d
    raf = requestAnimationFrame(autoScroll)
  }
  e.preventDefault()
  pointerY = e.clientY
  ghost.value = { x: e.clientX, y: e.clientY, label: pending.label }
  const target = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('[data-drop]')
  over.value = target?.dataset.drop ?? null
}
// near the top or bottom edge of the groups' scroll area, it scrolls
function autoScroll() {
  if (!drag.value) return
  if (scroller) {
    const r = scroller.getBoundingClientRect()
    const edge = 56
    if (pointerY < r.top + edge) scroller.scrollTop -= Math.ceil((r.top + edge - pointerY) / 4)
    else if (pointerY > r.bottom - edge) scroller.scrollTop += Math.ceil((pointerY - (r.bottom - edge)) / 4)
  }
  raf = requestAnimationFrame(autoScroll)
}
function up() {
  const d = drag.value
  const target = over.value
  stop()
  if (d && target) drop(d, target)
}
function stop() {
  pending = null
  drag.value = null
  over.value = null
  ghost.value = null
  cancelAnimationFrame(raf)
  window.removeEventListener('pointermove', move)
  window.removeEventListener('pointerup', up)
  window.removeEventListener('pointercancel', stop)
}
onBeforeUnmount(stop)

function drop(d: Drag, target: string) {
  if (target === 'all' || target === 'none') {
    if (d.kind === 'names') toAll(d.names, target === 'all')
    else if (d.kind === 'member') toAll([d.name], target === 'all')
    return
  }
  const [kind, key, index] = target.split(':')
  const g = groups.value.find((x) => x.key === Number(key))
  if (!g) return
  const at = kind === 'm' && Number(index) >= 0 ? Number(index) : undefined
  if (d.kind === 'group') {
    const from = groups.value.findIndex((x) => x.key === d.key)
    const to = groups.value.indexOf(g)
    if (from < 0 || from === to) return
    const [moved] = groups.value.splice(from, 1)
    groups.value.splice(to, 0, moved!)
    return
  }
  if (d.kind === 'names') {
    d.names.forEach((n, i) => add(g, n, at === undefined ? undefined : at + i))
    return
  }
  // a member: reorder in its group or move to another
  const src = groups.value.find((x) => x.key === d.from)
  if (!src) return
  if (src.key === g.key) {
    const from = g.proxies.indexOf(d.name)
    if (from < 0) return
    g.proxies.splice(from, 1)
    const to = at === undefined ? g.proxies.length : Math.min(at > from ? at - 1 : at, g.proxies.length)
    g.proxies.splice(to, 0, d.name)
    return
  }
  if (has(g, d.name)) return
  remove(src, d.name)
  add(g, d.name, at)
}
const gridEl = ref<HTMLElement | null>(null)

const problems = computed(() => {
  const names = groups.value.map((g) => g.name.trim())
  if (names.some((n) => !n)) return t('subcfg.emptyName')
  if (new Set(names).size !== names.length) return t('subcfg.dupName')
  return ''
})

async function save() {
  if (!props.subscriptionId || problems.value) return
  saving.value = true
  try {
    const renames: Record<string, string> = {}
    for (const g of groups.value) if (g.orig && g.orig !== g.name.trim()) renames[g.orig] = g.name.trim()
    await props.api.saveGroups(
      props.subscriptionId,
      groups.value.map((g) => ({ name: g.name.trim(), type: g.type, proxies: g.proxies, include_all: g.include_all })),
      renames,
    )
    feedback.success(t('subcfg.saved'))
    emit('saved')
    show.value = false
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AppDialog v-model:show="show" :title="`${t('subcfg.editNodes')} · ${name}`" width="100%" fixed-height>
    <template v-if="!narrow" #header-extra>
      <div class="mr-2 flex gap-2">
        <div class="m-zone" :class="over === 'none' ? 'is-over' : ''" data-drop="none">{{ t('subcfg.removeFromAll') }}</div>
        <div class="m-zone" :class="over === 'all' ? 'is-over' : ''" data-drop="all">{{ t('subcfg.addToAll') }}</div>
      </div>
    </template>

    <div v-if="loading" class="py-16 text-center text-[13px] text-ink-3">…</div>
    <div v-else class="flex min-h-0 gap-3" :class="narrow ? 'flex-col' : 'h-full flex-row'">
      <!-- the node panel (narrow screens: pinned on top) -->
      <aside
        class="flex flex-none flex-col gap-2"
        :class="narrow ? 'm-pinned order-1' : 'order-2 w-[250px] overflow-y-auto'"
      >
        <div class="flex flex-wrap items-center gap-2">
          <NButton size="small" @click="addGroup">
            <template #icon><Plus :size="15" /></template>
            {{ t('subcfg.addGroup') }}
          </NButton>
          <NButton size="small" type="primary" :loading="saving" :disabled="!!problems" @click="save">
            <template #icon><Check :size="15" /></template>
            {{ t('subcfg.apply') }}
          </NButton>
          <NButton
            size="small"
            :type="hideAdded ? 'primary' : 'default'"
            secondary
            :aria-label="t('subcfg.hideAdded')"
            :title="t('subcfg.hideAdded')"
            @click="hideAdded = !hideAdded"
          >
            <template #icon><EyeOff :size="15" /></template>
            <span v-if="!narrow">{{ t('subcfg.hideAdded') }}</span>
          </NButton>
        </div>
        <div v-if="problems" class="text-[12px] text-bad">{{ problems }}</div>
        <div v-if="narrow" class="grid grid-cols-2 gap-2">
          <div class="m-zone m-zone--small justify-center" :class="over === 'none' ? 'is-over' : ''" data-drop="none">{{ t('subcfg.removeFromAll') }}</div>
          <div class="m-zone m-zone--small justify-center" :class="over === 'all' ? 'is-over' : ''" data-drop="all">{{ t('subcfg.addToAll') }}</div>
        </div>
        <NInput v-model:value="query" size="small" clearable :placeholder="t('subcfg.filter')">
          <template #prefix><Search :size="14" class="text-ink-3" /></template>
        </NInput>
        <div class="m-group" :class="narrow ? 'max-h-[112px] overflow-y-auto' : ''">
          <div class="flex items-center gap-1.5 px-1">
            <span
              class="m-grip"
              :title="t('subcfg.dragAll')"
              @pointerdown="available.length && press($event, { kind: 'names', names: available }, `${t('subcfg.available')} · ${available.length}`)"
            >
              <GripVertical :size="13" />
            </span>
            <span class="text-[13px] font-semibold text-ink">{{ t('subcfg.available') }}</span>
            <span class="num text-[11.5px] text-ink-3">{{ available.length }} / {{ nodes.length }}</span>
          </div>
          <div :class="narrow ? 'flex flex-wrap gap-1.5' : 'flex flex-col gap-1'">
            <div v-for="n in available" :key="n" class="m-member" :class="narrow ? 'max-w-full' : ''">
              <span class="m-grip" @pointerdown="press($event, { kind: 'names', names: [n] }, n)"><GripVertical :size="12" /></span>
              <NDropdown trigger="click" :options="nodeMenu" @select="(k: string) => toAll([n], k === 'addAll')">
                <span class="min-w-0 flex-1 cursor-pointer truncate" :title="n">{{ n }}</span>
              </NDropdown>
            </div>
          </div>
          <div class="m-eyebrow mt-1 px-1">{{ t('subcfg.special') }}</div>
          <div :class="narrow ? 'flex flex-wrap gap-1.5' : 'flex flex-col gap-1'">
            <div v-for="s in specials" :key="s" class="m-member" :class="narrow ? 'max-w-full' : ''">
              <span class="m-grip" @pointerdown="press($event, { kind: 'names', names: [s] }, s)"><GripVertical :size="12" /></span>
              <span class="min-w-0 flex-1 truncate" :title="s">{{ s }}</span>
            </div>
          </div>
        </div>
      </aside>

      <!-- the groups -->
      <div class="min-h-0 min-w-0 flex-1" :class="narrow ? 'order-2' : 'order-1 overflow-y-auto pr-1'">
        <div class="mb-2 flex items-center justify-end gap-1 text-[12px] text-ink-3">
          {{ t('subcfg.columns') }}
          <button v-for="n in colChoices" :key="n" type="button" class="m-col-btn" :class="cols === n ? 'is-on' : ''" @click="cols = n">
            {{ n }}
          </button>
        </div>
        <div ref="gridEl" class="grid gap-2.5" :style="{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }">
          <section
            v-for="(g, gi) in groups"
            :key="g.key"
            class="m-group"
            :class="over === `g:${g.key}` ? 'is-over' : ''"
            :data-drop="`g:${g.key}`"
          >
            <header class="flex min-w-0 items-start gap-1">
              <span class="m-grip mt-0.5" :title="t('subcfg.dragGroup')" @pointerdown="press($event, { kind: 'group', key: g.key }, g.name)">
                <GripVertical :size="14" />
              </span>
              <div class="min-w-0 flex-1">
                <div v-if="renaming === g.key" :data-rename="g.key">
                  <NInput
                    v-model:value="renameDraft"
                    size="small"
                    @blur="commitRename(g)"
                    @keydown.enter.prevent="commitRename(g)"
                    @keydown.esc.prevent="renaming = null"
                  />
                </div>
                <button
                  v-else
                  type="button"
                  class="block max-w-full truncate text-left text-[13px] font-semibold text-ink"
                  :title="t('subcfg.rename')"
                  @dblclick="startRename(g)"
                  @click="narrow && startRename(g)"
                >
                  {{ g.name }}
                </button>
                <div class="truncate text-[11px] text-ink-3">{{ g.type }} · {{ t('subcfg.count', { n: members(g).length }) }}</div>
              </div>
            </header>
            <div class="flex items-center gap-0.5">
              <NSwitch v-model:value="g.include_all" size="small" />
              <span class="ml-1 mr-auto truncate text-[11.5px] text-ink-2">{{ t('subcfg.allNodes') }}</span>
              <NButton size="tiny" quaternary :aria-label="t('subcfg.sort')" :title="t('subcfg.sort')" @click="sortMembers(g)">
                <template #icon><ArrowDownUp :size="13" /></template>
              </NButton>
              <NButton size="tiny" quaternary :aria-label="t('subcfg.switchType')" :title="t('subcfg.switchType')" @click="cycleType(g)">
                <template #icon><Repeat :size="13" /></template>
              </NButton>
              <NButton size="tiny" quaternary type="error" :aria-label="t('common.delete')" @click="dropGroup(gi)">
                <template #icon><X :size="13" /></template>
              </NButton>
            </div>
            <div v-if="g.filter" class="mono truncate text-[11px] text-ink-3" :title="g.filter">{{ g.filter }}</div>
            <ul class="m-0 flex list-none flex-col gap-1 p-0">
              <li
                v-for="(m, mi) in members(g)"
                :key="m.name"
                class="m-member"
                :class="[m.auto ? 'is-auto' : '', over === `m:${g.key}:${m.auto ? -1 : mi}` ? 'is-over' : '']"
                :data-drop="`m:${g.key}:${m.auto ? -1 : mi}`"
              >
                <span v-if="!m.auto" class="m-grip" @pointerdown="press($event, { kind: 'member', from: g.key, name: m.name }, m.name)">
                  <GripVertical :size="12" />
                </span>
                <span class="min-w-0 flex-1 truncate" :title="m.name">{{ m.name }}</span>
                <NButton size="tiny" quaternary :aria-label="t('common.remove')" @click="remove(g, m.name)">
                  <template #icon><X :size="12" /></template>
                </NButton>
              </li>
            </ul>
          </section>
        </div>
      </div>
    </div>

    <!-- what is being dragged, under the pointer -->
    <Teleport to="body">
      <div v-if="ghost" class="m-ghost" :style="{ left: `${ghost.x + 12}px`, top: `${ghost.y + 12}px` }">{{ ghost.label }}</div>
    </Teleport>
  </AppDialog>
</template>

<style scoped>
/* flush with the top of the dialog's scroll area (it has 20px padding) */
.m-pinned {
  position: sticky;
  top: -20px;
  z-index: 5;
  margin: -20px -4px 0;
  padding: 20px 4px 8px;
  background: var(--m-surface);
  border-bottom: 1px solid var(--m-border);
}
.m-group {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: 5px;
  padding: 8px;
  border-radius: 8px;
  border: 1px solid var(--m-border);
  background: var(--m-surface);
}
.m-group.is-over {
  outline: 2px dashed var(--m-brand);
  outline-offset: 1px;
}
/* drag by the grip; touch-action none so a finger drags instead of scrolling */
.m-grip {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  min-height: 24px;
  cursor: grab;
  color: var(--m-text-3);
  touch-action: none;
}
.m-member {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 4px;
  min-height: 30px;
  padding: 0 2px 0 4px;
  border-radius: 6px;
  border: 1px solid var(--m-border);
  background: var(--m-surface);
  font-size: 12px;
  color: var(--m-text);
}
/* nodes the group takes through 全部节点 */
.m-member.is-auto {
  padding-left: 8px;
  border-style: dashed;
  color: var(--m-text-2);
}
.m-member.is-over {
  box-shadow: 0 -2px 0 var(--m-brand);
}
.m-zone {
  display: flex;
  align-items: center;
  height: 36px;
  padding: 0 12px;
  border: 1px dashed var(--m-border-strong);
  border-radius: 8px;
  font-size: 12.5px;
  font-weight: 400;
  color: var(--m-text-2);
}
.m-zone--small {
  height: 30px;
  font-size: 12px;
}
.m-zone.is-over {
  border-color: var(--m-brand);
  color: var(--m-text);
  background: var(--m-brand-softer);
}
.m-col-btn {
  width: 24px;
  height: 24px;
  border-radius: 5px;
  font-size: 12px;
  color: var(--m-text-2);
}
.m-col-btn.is-on {
  background: var(--m-brand);
  color: var(--m-on-brand, #fff);
}
.m-ghost {
  position: fixed;
  z-index: 10000;
  max-width: 240px;
  padding: 5px 10px;
  border-radius: 6px;
  background: var(--m-brand);
  color: var(--m-on-brand, #fff);
  font-size: 12.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  pointer-events: none;
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.18);
}
</style>
