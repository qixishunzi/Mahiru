<script setup lang="ts">
import { computed, ref, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect, NSpin } from 'naive-ui'
import { Layers, LogIn, LogOut, Repeat, Search, Server, Waypoints, Globe, ArrowDownToLine } from '@lucide/vue'
import type { ResourceRow } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { useRefStore, displayName } from '@/stores/refs'
import { protocolName } from '@/components/network/display'
import { errorMessage } from '@/utils/labels'
import { toneColor, toneOf } from '@/utils/status'
import { PALETTE_MIME, encodePaletteItem, type PaletteItem } from './chainModel'

defineProps<{ readonly: boolean }>()
const emit = defineEmits<{ pick: [PaletteItem] }>()
const { t } = useI18n()
const refs = useRefStore()

type Category = 'servers' | 'server-groups' | 'nodes' | 'external-nodes' | 'inbounds'
const category = ref<Category>('servers')
const q = ref('')
const rows = ref<ResourceRow[]>([])
const loading = ref(false)
const error = ref('')
let seq = 0
let timer: ReturnType<typeof setTimeout> | null = null

const categories = computed(() => [
  { label: t('chain.palette.servers'), value: 'servers' },
  { label: t('chain.palette.serverGroups'), value: 'server-groups' },
  { label: t('chain.palette.nodes'), value: 'nodes' },
  { label: t('chain.palette.externalNodes'), value: 'external-nodes' },
  { label: t('chain.palette.inbounds'), value: 'inbounds' },
])

const layerItems = computed<{ item: PaletteItem; label: string; icon: Component }[]>(() => [
  { item: { type: 'layer', kind: 'entry' }, label: t('chain.palette.entryLayer'), icon: LogIn },
  { item: { type: 'layer', kind: 'relay' }, label: t('chain.palette.relayLayer'), icon: Repeat },
  { item: { type: 'layer', kind: 'exit', exit: 'node' }, label: t('chain.palette.exitNode'), icon: LogOut },
  { item: { type: 'layer', kind: 'exit', exit: 'inbound' }, label: t('chain.palette.exitInbound'), icon: ArrowDownToLine },
  { item: { type: 'layer', kind: 'exit', exit: 'address' }, label: t('chain.palette.exitAddress'), icon: Globe },
  { item: { type: 'layer', kind: 'exit', exit: 'external_node' }, label: t('chain.palette.exitExternal'), icon: Waypoints },
])

async function load() {
  const my = ++seq
  loading.value = true
  error.value = ''
  try {
    const r = await resourceApi.list(category.value, { q: q.value || undefined, page_size: 50 })
    if (my !== seq) return
    rows.value = r.items
    refs.seed(category.value, r.items)
  } catch (e) {
    if (my !== seq) return
    rows.value = []
    error.value = errorMessage(e)
  } finally {
    if (my === seq) loading.value = false
  }
}

watch(category, () => {
  rows.value = []
  void load()
}, { immediate: true })

watch(q, () => {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => void load(), 250)
})

const itemType: Record<Category, Exclude<PaletteItem['type'], 'layer'>> = {
  servers: 'server',
  'server-groups': 'server_group',
  nodes: 'node',
  'external-nodes': 'external_node',
  inbounds: 'inbound',
}

function toItem(r: ResourceRow): PaletteItem {
  return { type: itemType[category.value], id: r.id, label: displayName(r) || r.id }
}

function sub(r: ResourceRow): string {
  const s = (k: string) => (typeof r[k] === 'string' ? (r[k] as string) : '')
  switch (category.value) {
    case 'servers':
      return [s('region'), s('public_ipv4') || s('comm_address')].filter(Boolean).join(' · ')
    case 'server-groups':
      return s('description')
    case 'nodes':
      return [s('type'), s('region')].filter(Boolean).join(' · ')
    case 'external-nodes':
      return [protocolName(s('protocol')), s('server') ? `${s('server')}:${String(r.port ?? '')}` : ''].filter(Boolean).join(' · ')
    case 'inbounds':
      return [protocolName(s('protocol')), r.port ? `:${String(r.port)}` : ''].filter(Boolean).join(' ')
  }
  return ''
}

function statusOf(r: ResourceRow): string {
  const v = category.value === 'servers' ? r.status : category.value === 'nodes' ? r.health : ''
  return typeof v === 'string' ? v : ''
}

function onDragStart(e: DragEvent, item: PaletteItem) {
  if (!e.dataTransfer) return
  e.dataTransfer.effectAllowed = 'copy'
  e.dataTransfer.setData(PALETTE_MIME, encodePaletteItem(item))
  e.dataTransfer.setData('text/plain', 'label' in item ? item.label : item.kind)
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <div class="m-eyebrow px-3 pb-1.5 pt-3">{{ t('chain.palette.layers') }}</div>
    <div class="grid grid-cols-2 gap-1.5 px-3">
      <button
        v-for="l in layerItems"
        :key="l.label"
        type="button"
        class="m-pal-chip"
        :draggable="!readonly"
        :disabled="readonly"
        :title="t('chain.palette.dragHint')"
        @dragstart="onDragStart($event, l.item)"
        @click="emit('pick', l.item)"
      >
        <component :is="l.icon" :size="13" class="flex-none text-ink-3" />
        <span class="truncate">{{ l.label }}</span>
      </button>
    </div>

    <div class="mt-3 flex flex-col gap-1.5 border-t border-line px-3 pt-3">
      <NSelect v-model:value="category" size="small" :options="categories" />
      <NInput v-model:value="q" size="small" clearable :placeholder="t('chain.palette.search')">
        <template #prefix><Search :size="13" class="text-ink-3" /></template>
      </NInput>
    </div>

    <div class="mt-2 min-h-0 flex-1 overflow-y-auto px-2 pb-3">
      <div v-if="loading && !rows.length" class="flex justify-center py-6"><NSpin size="small" /></div>
      <div v-else-if="error" class="px-1 py-4 text-[12px] text-ink-3">{{ t('chain.palette.loadFailed') }}: {{ error }}</div>
      <div v-else-if="!rows.length" class="px-1 py-4 text-[12px] text-ink-3">{{ t('chain.palette.empty') }}</div>
      <button
        v-for="r in rows"
        :key="r.id"
        type="button"
        class="m-pal-item"
        :draggable="!readonly"
        :disabled="readonly"
        @dragstart="onDragStart($event, toItem(r))"
        @click="emit('pick', toItem(r))"
      >
        <span class="flex min-w-0 items-center gap-1.5">
          <Layers v-if="category === 'server-groups'" :size="13" class="flex-none text-ink-3" />
          <Server v-else-if="category === 'servers'" :size="13" class="flex-none text-ink-3" />
          <span
            v-else
            class="h-1.5 w-1.5 flex-none rounded-full"
            :style="{ background: toneColor(toneOf(statusOf(r))) }"
          />
          <span class="truncate text-[12.5px] text-ink">{{ displayName(r) || r.id }}</span>
          <span
            v-if="category === 'servers' && statusOf(r)"
            class="ml-auto h-1.5 w-1.5 flex-none rounded-full"
            :style="{ background: toneColor(toneOf(statusOf(r))) }"
          />
        </span>
        <span v-if="sub(r)" class="block truncate text-left text-[11px] text-ink-3">{{ sub(r) }}</span>
      </button>
    </div>
    <div class="border-t border-line px-3 py-2 text-[11px] leading-snug text-ink-3">
      {{ readonly ? t('chain.editor.readOnly') : t('chain.palette.dragHint') }}
    </div>
  </div>
</template>

<style scoped>
.m-pal-chip {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  height: 28px;
  padding: 0 7px;
  border: 1px solid var(--m-border);
  border-radius: 6px;
  background: var(--m-surface);
  font-size: 11.5px;
  color: var(--m-text-2);
  cursor: grab;
}
.m-pal-chip:hover:not(:disabled) {
  border-color: var(--m-border-strong);
  color: var(--m-text);
}
.m-pal-item {
  display: block;
  width: 100%;
  padding: 6px 8px;
  border-radius: 6px;
  border: 1px solid transparent;
  background: transparent;
  cursor: grab;
  text-align: left;
}
.m-pal-item:hover:not(:disabled) {
  background: var(--m-surface-2);
  border-color: var(--m-border);
}
.m-pal-chip:disabled,
.m-pal-item:disabled {
  cursor: default;
  opacity: 0.7;
}
</style>
