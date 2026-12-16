<script lang="ts">
import { ref } from 'vue'

const sharedNow = ref(Date.now())
let subscribers = 0
let sharedTimer: ReturnType<typeof setInterval> | null = null

function subscribeNow(): () => void {
  if (subscribers === 0) {
    sharedNow.value = Date.now()
    sharedTimer = setInterval(() => {
      sharedNow.value = Date.now()
    }, 30_000)
  }
  subscribers++
  let active = true
  return () => {
    if (!active) return
    active = false
    subscribers = Math.max(0, subscribers - 1)
    if (subscribers === 0 && sharedTimer !== null) {
      clearInterval(sharedTimer)
      sharedTimer = null
    }
  }
}
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from 'vue'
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

// Subscribe to the single shared 30s clock only when displaying relative time.
let unsubscribe: (() => void) | null = null
const needsTick = computed(() => props.mode === 'relative' || props.mode === 'both')
watch(
  needsTick,
  (need) => {
    if (need && !unsubscribe) {
      unsubscribe = subscribeNow()
    } else if (!need && unsubscribe) {
      unsubscribe()
      unsubscribe = null
    }
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  unsubscribe?.()
  unsubscribe = null
})

const date = computed(() => parseDate(props.value))
const relative = computed(() => (date.value ? formatRelative(date.value, locale.value, sharedNow.value) : ''))
const absolute = computed(() => formatDateTime(date.value))
</script>

<template>
  <span v-if="!date" class="text-ink-3">{{ t('common.never') }}</span>
  <span v-else-if="mode === 'absolute'" class="num whitespace-nowrap">{{ absolute }}</span>
  <span v-else-if="mode === 'date'" class="num whitespace-nowrap" :title="absolute">{{ formatDate(date) }}</span>
  <div v-else-if="mode === 'both'" class="flex flex-col gap-0.5 leading-snug">
    <div class="whitespace-nowrap">{{ relative }}</div>
    <div class="num whitespace-nowrap text-[11.5px] text-ink-3">{{ absolute }}</div>
  </div>
  <NTooltip v-else :delay="300">
    <template #trigger>
      <span class="cursor-default whitespace-nowrap">{{ relative }}</span>
    </template>
    <span class="num">{{ absolute }}</span>
  </NTooltip>
</template>
