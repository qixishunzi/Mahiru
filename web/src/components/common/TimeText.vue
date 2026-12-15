<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTooltip } from 'naive-ui'
import { formatDate, formatDateTime, formatRelative, parseDate } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    value: string | number | Date | null | undefined
    /** relative (tooltip absolute), absolute, both (two lines), date */
    mode?: 'relative' | 'absolute' | 'both' | 'date'
  }>(),
  { mode: 'relative' },
)
const { locale, t } = useI18n()

// Re-render relative times every 30s.
const tick = ref(Date.now())
const timer = setInterval(() => (tick.value = Date.now()), 30000)
onBeforeUnmount(() => clearInterval(timer))

const date = computed(() => parseDate(props.value))
const relative = computed(() => (date.value ? formatRelative(date.value, locale.value, tick.value) : ''))
const absolute = computed(() => formatDateTime(date.value))
</script>

<template>
  <span v-if="!date" class="text-ink-3">{{ t('common.never') }}</span>
  <span v-else-if="mode === 'absolute'" class="num whitespace-nowrap">{{ absolute }}</span>
  <span v-else-if="mode === 'date'" class="num whitespace-nowrap" :title="absolute">{{ formatDate(date) }}</span>
  <span v-else-if="mode === 'both'" class="inline-flex flex-col gap-0.5 leading-snug">
    <span class="whitespace-nowrap">{{ relative }}</span>
    <span class="num whitespace-nowrap text-[11.5px] text-ink-3">{{ absolute }}</span>
  </span>
  <NTooltip v-else :delay="300">
    <template #trigger>
      <span class="cursor-default whitespace-nowrap">{{ relative }}</span>
    </template>
    <span class="num">{{ absolute }}</span>
  </NTooltip>
</template>
