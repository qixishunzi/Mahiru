<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NDatePicker, NRadioButton, NRadioGroup } from 'naive-ui'
import type { DayRange, UserPeriod } from '@/api/report'
import RefSelect from '@/components/resource/RefSelect.vue'
import { rangeToTs, tsToRange } from './report'

// A user, and 当前周期 / 上周期 (of their plan) / 自定义 (two dates).
defineProps<{ userId: string; period: UserPeriod; range: DayRange }>()
const emit = defineEmits<{ 'update:userId': [string]; 'update:period': [UserPeriod]; 'update:range': [DayRange] }>()
const { t } = useI18n()
</script>

<template>
  <div class="flex flex-wrap items-center gap-2">
    <div class="w-full sm:w-[220px]">
      <RefSelect
        resource="users"
        size="small"
        :model-value="userId || null"
        :placeholder="t('rpt.pickUser')"
        @update:model-value="(v) => emit('update:userId', typeof v === 'string' ? v : '')"
      />
    </div>
    <NRadioGroup size="small" :value="period" @update:value="(v: UserPeriod) => emit('update:period', v)">
      <NRadioButton value="current">{{ t('rpt.period.current') }}</NRadioButton>
      <NRadioButton value="previous">{{ t('rpt.period.previous') }}</NRadioButton>
      <NRadioButton value="custom">{{ t('rpt.period.custom') }}</NRadioButton>
    </NRadioGroup>
    <NDatePicker
      v-if="period === 'custom'"
      type="daterange"
      size="small"
      :value="rangeToTs(range)"
      :is-date-disabled="(d: number) => d > Date.now()"
      class="!w-[240px] max-w-full"
      @update:value="(v: [number, number] | null) => v && emit('update:range', tsToRange(v))"
    />
    <slot />
  </div>
</template>
