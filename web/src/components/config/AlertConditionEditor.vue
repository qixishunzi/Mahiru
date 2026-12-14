<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NInputNumber, NSelect } from 'naive-ui'
import type { AlertCondition } from '@/api/types'
import { alertEventSpec } from '@/api/config'
import { tOr } from '@/i18n'

// Condition inputs depend on the event: thresholds (metric/op/value/duration),
// expiry (days before) or quota (percent). Custom events show every input.

const props = withDefaults(
  defineProps<{ modelValue: AlertCondition | null | undefined; event: string | null | undefined; disabled?: boolean }>(),
  { disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [AlertCondition] }>()
const { t } = useI18n()

const cond = computed<AlertCondition>(() => props.modelValue ?? {})
const spec = computed(() => alertEventSpec(props.event))
const kind = computed(() => spec.value?.kind ?? (props.event ? 'custom' : 'none'))
const showThreshold = computed(() => kind.value === 'threshold' || kind.value === 'custom')
const showDays = computed(() => kind.value === 'days' || kind.value === 'custom')
const showPercent = computed(() => kind.value === 'percent' || kind.value === 'custom')

const opOptions = computed(() => {
  const list = kind.value === 'threshold' ? ['>=', '>'] : ['>=', '>', '<=', '<']
  return list.map((o) => ({ label: o, value: o }))
})

function set(patch: Partial<AlertCondition>) {
  const next: AlertCondition = { ...cond.value, ...patch }
  for (const [k, v] of Object.entries(next)) {
    if (v === undefined || v === null || v === '') delete next[k as keyof AlertCondition]
  }
  emit('update:modelValue', next)
}

const metricOptions = computed(() =>
  (spec.value?.metrics ?? []).map((m) => ({ label: tOr(`alert.metrics.${m}`, m), value: m })),
)
</script>

<template>
  <div class="flex w-full flex-col gap-3">
    <div v-if="kind === 'none' || kind === 'event'" class="rounded-md bg-surface-2 px-3 py-2 text-[12.5px] text-ink-3">
      {{ kind === 'none' ? t('alert.pickEventFirst') : t('alert.conditionNone') }}
    </div>
    <div v-if="showThreshold" class="grid grid-cols-1 gap-2 sm:grid-cols-[1fr_90px_1fr]">
      <div class="flex flex-col gap-1">
        <span class="text-[12px] text-ink-3">{{ t('alert.metric') }}</span>
        <NSelect
          v-if="metricOptions.length"
          size="small"
          :value="cond.metric ?? spec?.metrics?.[0] ?? null"
          :options="metricOptions"
          :disabled="disabled || metricOptions.length === 1"
          @update:value="(v: string) => set({ metric: v })"
        />
        <NInput v-else size="small" class="mono" :value="cond.metric ?? ''" :disabled="disabled" @update:value="(v: string) => set({ metric: v.trim() })" />
      </div>
      <div class="flex flex-col gap-1">
        <span class="text-[12px] text-ink-3">{{ t('alert.op') }}</span>
        <NSelect
          size="small"
          :value="cond.op ?? '>='"
          :options="opOptions"
          :disabled="disabled"
          @update:value="(v: string) => set({ op: v })"
        />
      </div>
      <div class="flex flex-col gap-1">
        <span class="text-[12px] text-ink-3">{{ t('alert.threshold') }}</span>
        <NInputNumber
          size="small"
          :value="cond.threshold ?? null"
          :disabled="disabled"
          class="w-full"
          @update:value="(v: number | null) => set({ threshold: v ?? undefined })"
        />
      </div>
      <div class="flex flex-col gap-1 sm:col-span-3">
        <span class="text-[12px] text-ink-3">{{ t('alert.duration') }}</span>
        <NInputNumber
          size="small"
          :value="cond.duration_sec ?? null"
          :min="0"
          :precision="0"
          :disabled="disabled"
          :placeholder="t('alert.durationHint')"
          class="w-full sm:max-w-[220px]"
          @update:value="(v: number | null) => set({ duration_sec: v ?? undefined })"
        />
      </div>
    </div>
    <div v-if="showDays" class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('alert.daysBefore') }}</span>
      <NInputNumber
        size="small"
        :value="cond.days_before ?? null"
        :min="0"
        :max="365"
        :precision="0"
        :disabled="disabled"
        class="w-full sm:max-w-[220px]"
        @update:value="(v: number | null) => set({ days_before: v ?? undefined })"
      />
    </div>
    <div v-if="showPercent" class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('alert.percent') }}</span>
      <NInputNumber
        size="small"
        :value="cond.percent ?? null"
        :min="1"
        :max="100"
        :precision="0"
        :disabled="disabled"
        class="w-full sm:max-w-[220px]"
        @update:value="(v: number | null) => set({ percent: v ?? undefined })"
      />
    </div>
  </div>
</template>
