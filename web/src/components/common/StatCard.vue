<script setup lang="ts">
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import { NSkeleton } from 'naive-ui'
import { ChevronRight } from '@lucide/vue'

defineProps<{
  label: string
  value?: string | number | null
  /** Secondary line under the value. */
  hint?: string
  to?: RouteLocationRaw
  loading?: boolean
}>()
</script>

<template>
  <component
    :is="to ? RouterLink : 'div'"
    :to="to"
    class="m-stat group m-panel flex min-w-0 flex-col gap-1.5 px-4 py-3.5"
    :class="to ? 'm-stat--link' : ''"
  >
    <div class="flex items-center justify-between gap-2">
      <span class="truncate text-[12.5px] text-ink-3">{{ label }}</span>
      <ChevronRight v-if="to" :size="14" class="text-ink-3 opacity-0 transition-opacity group-hover:opacity-100" />
    </div>
    <NSkeleton v-if="loading" text style="width: 60%; height: 28px" />
    <div v-else class="num truncate text-[20px] font-semibold leading-tight tracking-tight text-ink sm:text-[24px]">
      <slot name="value">{{ value ?? '—' }}</slot>
    </div>
    <div v-if="hint || $slots.default" class="min-h-[18px] text-[12px] text-ink-3">
      <slot>{{ hint }}</slot>
    </div>
  </component>
</template>

<style scoped>
.m-stat--link {
  transition: border-color 0.15s ease;
}
.m-stat--link:hover {
  border-color: var(--m-border-strong);
}
</style>
