<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UserStats } from '@/api/types'
import { formatBytes, formatNumber } from '@/utils/format'

// The users page summary: a row of counts and the state chips that filter
// the list (?state=online|over|near|expiring|expired).
const props = defineProps<{ stats: UserStats | null; state: string }>()
const emit = defineEmits<{ 'update:state': [string] }>()
const { t } = useI18n()

const st = computed(() => props.stats)
const chips = computed(() => {
  const s = st.value
  return [
    { key: '', label: t('common.all'), count: s?.total ?? null },
    { key: 'online', label: t('usr.state.online'), count: s?.online ?? null },
    { key: 'over', label: t('usr.state.over'), count: s?.over_quota ?? null },
    { key: 'near', label: t('usr.state.near'), count: s?.near_quota ?? null },
    { key: 'expiring', label: t('usr.state.expiring'), count: s?.expiring ?? null },
    { key: 'expired', label: t('usr.state.expired'), count: s?.expired ?? null },
  ]
})
</script>

<template>
  <div class="mb-4 flex flex-col gap-3">
    <div v-if="st" class="grid grid-cols-2 gap-2 sm:gap-3 md:grid-cols-3 xl:grid-cols-5">
      <div class="m-panel flex flex-col gap-0.5 px-3 py-2 sm:gap-1 sm:px-4 sm:py-3">
        <span class="text-[12.5px] text-ink-3">{{ t('usr.sum.total') }}</span>
        <span class="num text-[17px] font-semibold sm:text-[20px]">{{ formatNumber(st.total) }}</span>
        <span class="text-[12px] text-ink-3">{{ t('usr.sum.multiPlan', { n: st.multi_plan }) }}</span>
      </div>
      <div class="m-panel flex flex-col gap-0.5 px-3 py-2 sm:gap-1 sm:px-4 sm:py-3">
        <span class="text-[12.5px] text-ink-3">{{ t('usr.sum.activeToday') }}</span>
        <span class="num text-[17px] font-semibold sm:text-[20px]">{{ formatNumber(st.active_today) }}</span>
        <span class="text-[12px] text-ink-3">{{ t('usr.sum.onlineNow', { n: st.online }) }}</span>
      </div>
      <div class="m-panel flex flex-col gap-0.5 px-3 py-2 sm:gap-1 sm:px-4 sm:py-3">
        <span class="text-[12.5px] text-ink-3">{{ t('usr.sum.average') }}</span>
        <span class="num text-[17px] font-semibold sm:text-[20px]">{{ formatBytes(st.month_average) }}</span>
        <span class="text-[12px] text-ink-3">{{ t('usr.sum.thisMonth') }}</span>
      </div>
      <div class="m-panel flex flex-col gap-0.5 px-3 py-2 sm:gap-1 sm:px-4 sm:py-3">
        <span class="text-[12.5px] text-ink-3">{{ t('usr.sum.quota') }}</span>
        <span class="num text-[17px] font-semibold sm:text-[20px]" :class="st.over_quota ? 'text-bad' : ''">{{ st.over_quota }}</span>
        <span class="text-[12px]" :class="st.near_quota ? 'text-warn' : 'text-ink-3'">{{ t('usr.sum.near', { n: st.near_quota }) }}</span>
      </div>
      <div class="m-panel col-span-2 flex flex-col gap-0.5 px-3 py-2 sm:gap-1 sm:px-4 sm:py-3 md:col-span-1">
        <span class="text-[12.5px] text-ink-3">{{ t('usr.sum.expiring') }}</span>
        <span class="num text-[17px] font-semibold sm:text-[20px]" :class="st.expiring ? 'text-warn' : ''">{{ st.expiring }}</span>
        <span class="text-[12px] text-ink-3">{{ t('usr.sum.expired', { n: st.expired }) }}</span>
      </div>
    </div>

    <div class="inline-flex flex-wrap self-start rounded-md border border-line p-0.5" role="group" :aria-label="t('fields.status')">
      <button
        v-for="c in chips"
        :key="c.key"
        type="button"
        class="h-7 rounded px-2.5 text-[12.5px]"
        :class="state === c.key ? 'bg-brand-soft font-medium text-ink' : 'text-ink-2 hover:text-ink'"
        :aria-pressed="state === c.key"
        @click="emit('update:state', c.key)"
      >
        {{ c.label }}<span v-if="c.count !== null" class="num ml-1 text-ink-3">{{ c.count }}</span>
      </button>
    </div>
  </div>
</template>
