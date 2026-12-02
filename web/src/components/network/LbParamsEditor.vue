<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInputNumber, NSelect } from 'naive-ui'
import type { LBParams } from '@/api/types'
import Labeled from './Labeled.vue'

// Load balancing parameters (NETWORK.md). Strategy specific parameters are
// shown for the selected strategy; without a strategy everything is shown.

const props = withDefaults(
  defineProps<{ modelValue: LBParams | null | undefined; strategy?: string | null; disabled?: boolean }>(),
  { strategy: null, disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [LBParams] }>()
const { t } = useI18n()

const SCORE_KEYS = ['latency', 'loss', 'load', 'traffic', 'bandwidth', 'uptime', 'weight'] as const

const v = computed<LBParams>(() => props.modelValue ?? {})
const showHysteresis = computed(() => !props.strategy || props.strategy === 'lowest_latency' || props.strategy === 'score')
const showScore = computed(() => !props.strategy || props.strategy === 'score')
const showHash = computed(() => !props.strategy || props.strategy === 'consistent_hash' || props.strategy === 'source_hash')

function patch(p: Partial<LBParams>) {
  emit('update:modelValue', { ...v.value, ...p })
}

function setWeight(key: string, x: number | null) {
  const w = { ...(v.value.score_weights ?? {}) }
  if (x === null) delete w[key]
  else w[key] = x
  patch({ score_weights: w })
}
</script>

<template>
  <div class="m-panel flex w-full flex-col gap-3 bg-surface-2 p-3">
    <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
      <Labeled v-if="showHysteresis" :label="t('netc.lb.hysteresis')" :hint="t('netc.lb.hysteresisHint')">
        <NInputNumber size="small" :value="v.hysteresis_pct ?? null" :min="0" :max="100" :disabled="disabled" @update:value="(x: number | null) => patch({ hysteresis_pct: x ?? undefined })" />
      </Labeled>
      <Labeled :label="t('netc.lb.cooldown')">
        <NInputNumber size="small" :value="v.cooldown_sec ?? null" :min="0" :disabled="disabled" @update:value="(x: number | null) => patch({ cooldown_sec: x ?? undefined })" />
      </Labeled>
      <Labeled :label="t('netc.lb.drain')">
        <NInputNumber size="small" :value="v.drain_sec ?? null" :min="0" :disabled="disabled" @update:value="(x: number | null) => patch({ drain_sec: x ?? undefined })" />
      </Labeled>
      <Labeled :label="t('netc.lb.maxFailover')">
        <NInputNumber size="small" :value="v.max_failover_per_min ?? null" :min="0" :disabled="disabled" @update:value="(x: number | null) => patch({ max_failover_per_min: x ?? undefined })" />
      </Labeled>
      <Labeled v-if="showHash" :label="t('netc.lb.hashKey')">
        <NSelect
          size="small"
          clearable
          :value="v.hash_key ?? null"
          :disabled="disabled"
          :options="[
            { label: t('netc.lb.hashSourceIp'), value: 'source_ip' },
            { label: t('netc.lb.hashSourceIpPort'), value: 'source_ip_port' },
          ]"
          @update:value="(x: string | null) => patch({ hash_key: x ?? undefined })"
        />
      </Labeled>
    </div>
    <div v-if="showScore">
      <div class="m-eyebrow mb-2">{{ t('netc.lb.scoreWeights') }}</div>
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Labeled v-for="k in SCORE_KEYS" :key="k" :label="t(`netc.lb.w.${k}`)">
          <NInputNumber
            size="small"
            :value="v.score_weights?.[k] ?? null"
            :min="0"
            :max="100"
            :disabled="disabled"
            @update:value="(x: number | null) => setWeight(k, x)"
          />
        </Labeled>
      </div>
    </div>
  </div>
</template>
