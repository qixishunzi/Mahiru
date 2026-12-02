<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDatePicker, NRadioButton, NRadioGroup } from 'naive-ui'
import type { DayRange } from '@/api/report'
import { RANGE_PRESETS, presetRange, rangeToTs, tsToRange, type RangePreset } from './report'

// 本月 / 近 30 天 / 上月, or any two dates.
const props = defineProps<{ modelValue: DayRange }>()
const emit = defineEmits<{ 'update:modelValue': [DayRange] }>()
const { t } = useI18n()

const active = computed<RangePreset | null>(() => {
  for (const p of RANGE_PRESETS) {
    const r = presetRange(p)
    if (r.from === props.modelValue.from && r.to === props.modelValue.to) return p
  }
  return null
})
const ts = computed(() => rangeToTs(props.modelValue))
</script>

<template>
  <div class="flex flex-wrap items-center gap-2">
    <NRadioGroup size="small" :value="active" @update:value="(p: RangePreset) => emit('update:modelValue', presetRange(p))">
      <NRadioButton v-for="p in RANGE_PRESETS" :key="p" :value="p">{{ t(`rpt.preset.${p}`) }}</NRadioButton>
    </NRadioGroup>
    <NDatePicker
      type="daterange"
      size="small"
      :value="ts"
      :is-date-disabled="(d: number) => d > Date.now()"
      class="!w-[240px] max-w-full"
      @update:value="(v: [number, number] | null) => v && emit('update:modelValue', tsToRange(v))"
    />
  </div>
</template>
