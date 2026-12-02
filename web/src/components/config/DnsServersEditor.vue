<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect, NSwitch } from 'naive-ui'
import { ArrowDown, ArrowUp, Plus, Trash2 } from '@lucide/vue'
import type { DNSServerSpec } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'

const props = withDefaults(defineProps<{ modelValue: DNSServerSpec[] | null | undefined; disabled?: boolean }>(), {
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [DNSServerSpec[]] }>()
const { t } = useI18n()

const list = computed<DNSServerSpec[]>(() => props.modelValue ?? [])
// Examples live in script: double slashes inside template attributes break vue-tsc codegen.
const ADDRESS_EXAMPLE = 'https://1.1.1.1/dns-query'
const BOOTSTRAP_EXAMPLE = 'udp://223.5.5.5'
const STRATEGIES = ['prefer_ipv4', 'prefer_ipv6', 'ipv4_only', 'ipv6_only']
const strategyOptions = computed(() => STRATEGIES.map((s) => ({ label: enumLabel(s), value: s })))

const duplicates = computed(() => {
  const seen = new Map<string, number>()
  for (const s of list.value) if (s.tag) seen.set(s.tag, (seen.get(s.tag) ?? 0) + 1)
  return new Set([...seen.entries()].filter(([, n]) => n > 1).map(([k]) => k))
})

function update(i: number, patch: Partial<DNSServerSpec>) {
  const next = list.value.map((s, j) => (j === i ? { ...s, ...patch } : s))
  emit('update:modelValue', next)
}

function add() {
  const n = list.value.length + 1
  emit('update:modelValue', [...list.value, { tag: `dns${n}`, address: '' }])
}

function remove(i: number) {
  emit(
    'update:modelValue',
    list.value.filter((_, j) => j !== i),
  )
}

function move(i: number, d: -1 | 1) {
  const next = [...list.value]
  const j = i + d
  if (j < 0 || j >= next.length) return
  ;[next[i], next[j]] = [next[j]!, next[i]!]
  emit('update:modelValue', next)
}
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div v-if="!list.length" class="rounded-md border border-dashed border-line px-3 py-4 text-center text-[12.5px] text-ink-3">
      {{ t('dnsp.noServers') }}
    </div>
    <div v-for="(s, i) in list" :key="i" class="rounded-md border border-line bg-surface p-3">
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-[140px_1fr]">
        <div class="flex flex-col gap-1">
          <span class="text-[12px] text-ink-3">{{ t('dnsp.serverTag') }}</span>
          <NInput
            size="small"
            class="mono"
            :value="s.tag"
            :disabled="disabled"
            :status="!s.tag || duplicates.has(s.tag) ? 'error' : undefined"
            @update:value="(v: string) => update(i, { tag: v.trim() })"
          />
        </div>
        <div class="flex flex-col gap-1">
          <span class="text-[12px] text-ink-3">{{ t('dnsp.serverAddress') }}</span>
          <NInput
            size="small"
            class="mono"
            :value="s.address"
            :placeholder="ADDRESS_EXAMPLE"
            :disabled="disabled"
            :status="!s.address ? 'error' : undefined"
            @update:value="(v: string) => update(i, { address: v.trim() })"
          />
        </div>
      </div>
      <div class="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-2">
        <div class="flex flex-col gap-1">
          <span class="text-[12px] text-ink-3">{{ t('dnsp.strategy') }}</span>
          <NSelect
            size="small"
            clearable
            :value="s.strategy || null"
            :options="strategyOptions"
            :disabled="disabled"
            :placeholder="t('common.auto')"
            @update:value="(v: string | null) => update(i, { strategy: v ?? undefined })"
          />
        </div>
        <div class="flex flex-col gap-1">
          <span class="text-[12px] text-ink-3">{{ t('dnsp.detour') }}</span>
          <RefSelect
            resource="outbounds"
            size="small"
            :model-value="s.detour_outbound_id ?? null"
            :disabled="disabled"
            :placeholder="t('enum.direct')"
            @update:model-value="(v) => update(i, { detour_outbound_id: (v as string | null) ?? undefined })"
          />
        </div>
        <div class="flex flex-col gap-1">
          <span class="text-[12px] text-ink-3">{{ t('dnsp.bootstrap') }}</span>
          <NInput
            size="small"
            class="mono"
            :value="s.bootstrap ?? ''"
            :placeholder="BOOTSTRAP_EXAMPLE"
            :disabled="disabled"
            @update:value="(v: string) => update(i, { bootstrap: v.trim() || undefined })"
          />
        </div>
        <div class="flex items-end justify-between gap-2">
          <label class="flex items-center gap-2 pb-1 text-[12.5px] text-ink-2">
            <NSwitch
              size="small"
              :value="!!s.client_side"
              :disabled="disabled"
              @update:value="(v: boolean) => update(i, { client_side: v || undefined })"
            />
            {{ t('dnsp.clientSide') }}
          </label>
          <div v-if="!disabled" class="flex items-center gap-0.5">
            <NButton size="tiny" quaternary :disabled="i === 0" :aria-label="t('dnsp.moveUp')" @click="move(i, -1)">
              <template #icon><ArrowUp :size="14" /></template>
            </NButton>
            <NButton size="tiny" quaternary :disabled="i === list.length - 1" :aria-label="t('dnsp.moveDown')" @click="move(i, 1)">
              <template #icon><ArrowDown :size="14" /></template>
            </NButton>
            <NButton size="tiny" quaternary type="error" :aria-label="t('common.remove')" @click="remove(i)">
              <template #icon><Trash2 :size="14" /></template>
            </NButton>
          </div>
        </div>
      </div>
      <div v-if="s.tag && duplicates.has(s.tag)" class="mt-1 text-[12px] text-bad">{{ t('dnsp.duplicateTag', { tag: s.tag }) }}</div>
    </div>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <span class="text-[12px] text-ink-3">{{ t('dnsp.addressHint') }}</span>
      <NButton v-if="!disabled" size="small" secondary @click="add">
        <template #icon><Plus :size="14" /></template>
        {{ t('dnsp.addServer') }}
      </NButton>
    </div>
  </div>
</template>
