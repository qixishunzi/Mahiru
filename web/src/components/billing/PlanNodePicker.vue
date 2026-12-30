<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NCheckbox, NInput, NSpin, NTag } from 'naive-ui'
import { Search } from '@lucide/vue'
import type { Node, NodeLimitOverride, ResourceRow } from '@/api/types'
import NodeLimitFields from './NodeLimitFields.vue'
import { resourceApi } from '@/api/resources'
import { errorMessage } from '@/utils/labels'
import { countryFlag, protocolDetail, protocolName } from '@/components/network/display'

// The nodes a plan offers: every node, grouped by server, ticked on or off
// (with select all / none per server and a search). Used by the plan form.
// With `limits`, a ticked node can get its own speed / connection limit
// (节点限速; empty = the plan's general limit).
const props = defineProps<{ modelValue: string[]; limits?: Record<string, NodeLimitOverride> | null }>()
const emit = defineEmits<{ 'update:modelValue': [string[]]; 'update:limits': [Record<string, NodeLimitOverride>] }>()
const { t } = useI18n()

const nodes = ref<Node[]>([])
const serverNames = ref<Record<string, string>>({})
const loading = ref(true)
const loadError = ref('')
const q = ref('')

async function all(res: string): Promise<ResourceRow[]> {
  const out: ResourceRow[] = []
  for (let page = 1; page < 50; page++) {
    const r = await resourceApi.list(res, { page, page_size: 200 })
    out.push(...r.items)
    if (out.length >= (r.meta?.total ?? 0) || !r.items.length) break
  }
  return out
}

onMounted(async () => {
  try {
    const [ns, ss] = await Promise.all([all('nodes'), all('servers')])
    nodes.value = (ns as unknown as Node[]).filter((n) => !n.owner_user_id)
    serverNames.value = Object.fromEntries(ss.map((s) => [s.id, String(s.name ?? s.id)]))
  } catch (e) {
    loadError.value = errorMessage(e)
  } finally {
    loading.value = false
  }
})

const selected = computed(() => new Set(props.modelValue))
const groups = computed(() => {
  const term = q.value.trim().toLowerCase()
  const by = new Map<string, Node[]>()
  for (const n of nodes.value) {
    const hay = `${n.name} ${n.protocol ?? ''} ${protocolName(n.protocol)} ${n.connect ?? ''} ${serverNames.value[n.server_id ?? ''] ?? ''}`.toLowerCase()
    if (term && !hay.includes(term)) continue
    const key = n.server_id ?? ''
    by.set(key, [...(by.get(key) ?? []), n])
  }
  return [...by.entries()]
    .map(([id, list]) => ({ id, name: id ? (serverNames.value[id] ?? id) : t('plan.nodesOther'), nodes: list }))
    .sort((a, b) => a.name.localeCompare(b.name))
})
// ids the picker knows nothing about (deleted nodes) are kept as they are
const unknownIds = computed(() => props.modelValue.filter((id) => !nodes.value.some((n) => n.id === id)))

function set(ids: string[], on: boolean) {
  const next = new Set(props.modelValue)
  for (const id of ids) {
    if (on) next.add(id)
    else next.delete(id)
  }
  emit('update:modelValue', [...next])
  // an unticked node keeps no limit of its own
  if (!on && props.limits && ids.some((id) => id in props.limits!)) {
    const lim = { ...props.limits }
    for (const id of ids) delete lim[id]
    emit('update:limits', lim)
  }
}
function setLimit(id: string, v: NodeLimitOverride | undefined) {
  const next = { ...(props.limits ?? {}) }
  if (v) next[id] = v
  else delete next[id]
  emit('update:limits', next)
}
const withLimits = computed(() => props.limits !== undefined)

const groupState = (list: Node[]) => {
  const n = list.filter((x) => selected.value.has(x.id)).length
  return { checked: n > 0 && n === list.length, indeterminate: n > 0 && n < list.length }
}
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div class="flex flex-wrap items-center gap-2">
      <NInput v-model:value="q" size="small" clearable :placeholder="t('plan.nodesSearch')" style="max-width: 260px">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
      <span class="text-[12.5px] text-ink-3">{{
        t('plan.nodesSelected', { n: modelValue.length - unknownIds.length, total: nodes.length })
      }}</span>
    </div>
    <NSpin v-if="loading" size="small" />
    <div v-else-if="loadError" class="text-[12.5px] text-bad">{{ loadError }}</div>
    <div v-else-if="!groups.length" class="text-[12.5px] text-ink-3">{{ t('plan.nodesNone') }}</div>
    <template v-else>
      <div class="max-h-[340px] overflow-y-auto rounded-md border border-line">
        <div v-for="g in groups" :key="g.id" class="border-b border-line last:border-b-0">
          <div class="flex items-center gap-2 bg-surface-2 px-3 py-1.5">
            <NCheckbox
              :checked="groupState(g.nodes).checked"
              :indeterminate="groupState(g.nodes).indeterminate"
              @update:checked="
                (v: boolean) =>
                  set(
                    g.nodes.map((n) => n.id),
                    v,
                  )
              "
            >
              <span class="text-[12.5px] font-medium">{{ g.name }}</span>
            </NCheckbox>
            <span class="num text-[12px] text-ink-3">{{ g.nodes.filter((n) => selected.has(n.id)).length }} / {{ g.nodes.length }}</span>
          </div>
          <div v-for="n in g.nodes" :key="n.id" class="flex items-center gap-2 px-3 py-1.5 hover:bg-surface-2">
            <label class="flex min-w-0 flex-1 cursor-pointer items-center gap-2">
              <NCheckbox :checked="selected.has(n.id)" @update:checked="(v: boolean) => set([n.id], v)" />
              <span v-if="countryFlag(n.country_code)">{{ countryFlag(n.country_code) }}</span>
              <span class="min-w-0 flex-1 truncate text-[13px]">{{ n.name }}</span>
            </label>
            <NTag v-if="n.protocol" size="tiny" :bordered="false">{{ protocolName(n.protocol) }}</NTag>
            <span
              v-if="protocolDetail(n.protocol, n.transport, n.security) && !(withLimits && selected.has(n.id))"
              class="hidden text-[11.5px] text-ink-3 sm:inline"
            >
              {{ protocolDetail(n.protocol, n.transport, n.security) }}
            </span>
            <span v-if="!n.enabled" class="text-[11.5px] text-ink-3">{{ t('common.disabled') }}</span>
            <NodeLimitFields v-if="withLimits && selected.has(n.id)" :value="limits?.[n.id]" @update:value="(v) => setLimit(n.id, v)" />
          </div>
        </div>
      </div>
    </template>
  </div>
</template>
