<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NButton, NInputNumber, NSelect } from 'naive-ui'
import { Plus, Trash2 } from '@lucide/vue'
import type { AutoLimitRule } from '@/api/types'

// 自动限速规则, like miaomiaowux: a user running too fast is slowed down for
// a while. Speeds are edited in Mbps and stored in bits per second.
const props = defineProps<{ modelValue: AutoLimitRule[] | null | undefined; disabled?: boolean; emptyHint: string }>()
const emit = defineEmits<{ 'update:modelValue': [AutoLimitRule[]] }>()
const { t } = useI18n()

const MBPS = 1_000_000
const rules = () => props.modelValue ?? []
function set(i: number, patch: Partial<AutoLimitRule>) {
  emit(
    'update:modelValue',
    rules().map((r, k) => (k === i ? { ...r, ...patch } : r)),
  )
}
function add() {
  emit('update:modelValue', [
    ...rules(),
    { trigger: 'sustained', threshold_bps: 1000 * MBPS, limit_bps: 200 * MBPS, duration_sec: 30, limit_sec: 300 },
  ])
}
function remove(i: number) {
  emit(
    'update:modelValue',
    rules().filter((_, k) => k !== i),
  )
}
function setTrigger(i: number, trigger: AutoLimitRule['trigger']) {
  const r = rules()[i]!
  set(
    i,
    trigger === 'burst'
      ? { trigger, window_sec: r.window_sec || 60, count: r.count || 3, duration_sec: undefined }
      : { trigger, duration_sec: r.duration_sec || 30, window_sec: undefined, count: undefined },
  )
}
// the slowdown stays below the threshold
function setThreshold(i: number, v: number) {
  const r = rules()[i]!
  const limit = mbps(r.limit_bps) ?? 1
  set(i, { threshold_bps: v * MBPS, limit_bps: Math.min(limit, v - 1) * MBPS })
}
const triggerOptions = () => [
  { label: t('autoLimit.trigger.sustained'), value: 'sustained' },
  { label: t('autoLimit.trigger.burst'), value: 'burst' },
]
const mbps = (bps: number | undefined) => (bps ? Math.round(bps / MBPS) : null)
</script>

<template>
  <div class="flex w-full flex-col gap-2.5">
    <div v-if="!rules().length" class="rounded-md border border-dashed border-line px-3 py-3 text-center text-[12.5px] text-ink-3">
      {{ emptyHint }}
    </div>
    <div v-for="(r, i) in rules()" :key="i" class="rounded-md border border-line p-3">
      <div class="flex items-center gap-2">
        <NSelect
          :value="r.trigger"
          :options="triggerOptions()"
          :disabled="disabled"
          class="min-w-0 flex-1"
          @update:value="(v: AutoLimitRule['trigger']) => setTrigger(i, v)"
        />
        <NButton quaternary circle :disabled="disabled" :aria-label="t('common.delete')" @click="remove(i)">
          <template #icon><Trash2 :size="15" /></template>
        </NButton>
      </div>
      <div class="mt-0.5 text-[11.5px] text-ink-3">{{ t(`autoLimit.triggerHint.${r.trigger}`) }}</div>
      <div class="mt-2 grid grid-cols-2 gap-x-3 gap-y-2 text-[12px] text-ink-2">
        <label class="flex flex-col gap-1">
          {{ t('autoLimit.threshold') }}
          <NInputNumber
            :value="mbps(r.threshold_bps)"
            :min="2"
            :precision="0"
            :disabled="disabled"
            @update:value="(v: number | null) => setThreshold(i, v ?? 2)"
          >
            <template #suffix><span class="text-ink-3">Mbps</span></template>
          </NInputNumber>
        </label>
        <label class="flex flex-col gap-1">
          {{ t('autoLimit.limit') }}
          <NInputNumber
            :value="mbps(r.limit_bps)"
            :min="1"
            :max="Math.max((mbps(r.threshold_bps) ?? 2) - 1, 1)"
            :precision="0"
            :disabled="disabled"
            @update:value="(v: number | null) => set(i, { limit_bps: (v ?? 0) * MBPS })"
          >
            <template #suffix><span class="text-ink-3">Mbps</span></template>
          </NInputNumber>
        </label>
        <label v-if="r.trigger === 'sustained'" class="flex flex-col gap-1">
          {{ t('autoLimit.duration') }}
          <NInputNumber
            :value="r.duration_sec ?? null"
            :min="3"
            :precision="0"
            :disabled="disabled"
            @update:value="(v: number | null) => set(i, { duration_sec: v ?? 3 })"
          >
            <template #suffix><span class="text-ink-3">{{ t('autoLimit.sec') }}</span></template>
          </NInputNumber>
        </label>
        <template v-else>
          <label class="flex flex-col gap-1">
            {{ t('autoLimit.window') }}
            <NInputNumber
              :value="r.window_sec ?? null"
              :min="3"
              :precision="0"
              :disabled="disabled"
              @update:value="(v: number | null) => set(i, { window_sec: v ?? 60 })"
            >
              <template #suffix><span class="text-ink-3">{{ t('autoLimit.sec') }}</span></template>
            </NInputNumber>
          </label>
          <label class="flex flex-col gap-1">
            {{ t('autoLimit.count') }}
            <NInputNumber :value="r.count ?? null" :min="1" :precision="0" :disabled="disabled" @update:value="(v: number | null) => set(i, { count: v ?? 1 })" />
          </label>
        </template>
        <label class="flex flex-col gap-1">
          {{ t('autoLimit.limitFor') }}
          <NInputNumber
            :value="r.limit_sec ?? null"
            :min="1"
            :precision="0"
            :disabled="disabled"
            @update:value="(v: number | null) => set(i, { limit_sec: v ?? 60 })"
          >
            <template #suffix><span class="text-ink-3">{{ t('autoLimit.sec') }}</span></template>
          </NInputNumber>
        </label>
      </div>
    </div>
    <div>
      <NButton size="small" :disabled="disabled || rules().length >= 10" @click="add">
        <template #icon><Plus :size="14" /></template>
        {{ t('autoLimit.add') }}
      </NButton>
    </div>
  </div>
</template>
