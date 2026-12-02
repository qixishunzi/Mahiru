<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import { Plus, Trash2 } from '@lucide/vue'
import type { ForwardTarget } from '@/api/types'
import RefSelect from '@/components/resource/RefSelect.vue'
import Labeled from './Labeled.vue'

// Upstream targets of a forward rule: plain addresses, managed nodes (their
// public address/port) or servers (their connect address + a port).

const props = withDefaults(defineProps<{ modelValue: ForwardTarget[] | null | undefined; disabled?: boolean }>(), {
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [ForwardTarget[]] }>()
const { t } = useI18n()

const list = computed<ForwardTarget[]>(() => props.modelValue ?? [])
const kinds = computed(() => [
  { label: t('netc.targets.kindAddress'), value: 'address' },
  { label: t('netc.targets.kindNode'), value: 'node' },
  { label: t('netc.targets.kindServer'), value: 'server' },
])

function update(i: number, p: Partial<ForwardTarget>) {
  const next = list.value.map((x, j) => (j === i ? { ...x, ...p } : x))
  emit('update:modelValue', next)
}

function setKind(i: number, kind: string) {
  const cur = list.value[i] ?? {}
  // drop fields of the previous kind so the backend sees a consistent target
  update(i, { kind, address: kind === 'address' ? cur.address : undefined, node_id: kind === 'node' ? cur.node_id : undefined, server_id: kind === 'server' ? cur.server_id : undefined, port: kind === 'node' ? undefined : cur.port })
}

function add() {
  emit('update:modelValue', [...list.value, { kind: 'address', address: '', port: undefined, weight: 1 }])
}

function remove(i: number) {
  emit('update:modelValue', list.value.filter((_, j) => j !== i))
}
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div v-for="(tg, i) in list" :key="i" class="m-panel flex flex-col gap-2 bg-surface-2 p-3">
      <div class="flex items-center justify-between gap-2">
        <span class="m-eyebrow">{{ t('netc.targets.item', { n: i + 1 }) }}</span>
        <NButton size="tiny" quaternary :disabled="disabled" :aria-label="t('common.remove')" @click="remove(i)">
          <template #icon><Trash2 :size="14" /></template>
        </NButton>
      </div>
      <div class="grid grid-cols-2 gap-2 sm:grid-cols-[140px_1fr_110px]">
        <Labeled :label="t('netc.targets.kind')">
          <NSelect size="small" :value="tg.kind || 'address'" :options="kinds" :disabled="disabled" @update:value="(k: string) => setKind(i, k)" />
        </Labeled>
        <Labeled v-if="(tg.kind || 'address') === 'address'" :label="t('netc.targets.address')" class="col-span-2 sm:col-span-1">
          <NInput size="small" :value="tg.address ?? ''" :disabled="disabled" placeholder="203.0.113.10 / example.com" @update:value="(x: string) => update(i, { address: x })" />
        </Labeled>
        <Labeled v-else-if="tg.kind === 'node'" :label="t('netc.targets.node')" class="col-span-2 sm:col-span-2">
          <RefSelect resource="nodes" size="small" :model-value="tg.node_id ?? null" :disabled="disabled" @update:model-value="(x) => update(i, { node_id: (x as string | null) ?? undefined })" />
        </Labeled>
        <Labeled v-else :label="t('netc.targets.server')" class="col-span-2 sm:col-span-1">
          <RefSelect resource="servers" size="small" :model-value="tg.server_id ?? null" :disabled="disabled" @update:model-value="(x) => update(i, { server_id: (x as string | null) ?? undefined })" />
        </Labeled>
        <Labeled v-if="tg.kind !== 'node'" :label="t('netc.targets.port')">
          <NInputNumber size="small" :value="tg.port ?? null" :min="1" :max="65535" :disabled="disabled" @update:value="(x: number | null) => update(i, { port: x ?? undefined })" />
        </Labeled>
      </div>
      <div class="flex flex-wrap items-center gap-x-5 gap-y-2">
        <label class="flex items-center gap-2 text-[12.5px] text-ink-2">
          {{ t('netc.targets.weight') }}
          <NInputNumber size="small" style="width: 96px" :value="tg.weight ?? null" :min="0" :max="1000" :disabled="disabled" placeholder="1" @update:value="(x: number | null) => update(i, { weight: x ?? undefined })" />
        </label>
        <label class="flex items-center gap-2 text-[12.5px] text-ink-2">
          {{ t('netc.targets.backup') }}
          <NSwitch size="small" :value="!!tg.backup" :disabled="disabled" @update:value="(x: boolean) => update(i, { backup: x || undefined })" />
        </label>
      </div>
    </div>
    <div v-if="!list.length" class="rounded-md border border-dashed border-line px-3 py-4 text-center text-[12.5px] text-ink-3">
      {{ t('netc.targets.empty') }}
    </div>
    <div>
      <NButton size="small" secondary :disabled="disabled" @click="add">
        <template #icon><Plus :size="14" /></template>
        {{ t('netc.targets.add') }}
      </NButton>
    </div>
  </div>
</template>
