<script setup lang="ts">
import { inject } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import { ArrowLeft } from '@lucide/vue'
import { IN_HUB } from '@/layouts/hub'

// Pages carry no description line: the title (or, inside a section, its tab
// bar) names the page and the actions sit on the right.
defineProps<{
  title: string
  back?: RouteLocationRaw
}>()

// Inside a section's tab the section title and tab bar already name the page:
// only the actions remain.
const inHub = inject(IN_HUB, false)
</script>

<template>
  <header
    v-if="inHub && !back && ($slots.default || $slots.meta)"
    class="m-page-header mb-4 flex flex-col gap-2 md:flex-row md:items-center"
    :class="$slots.meta ? 'md:justify-between' : 'md:justify-end'"
  >
    <div v-if="$slots.meta" class="min-w-0">
      <slot name="meta" />
    </div>
    <div v-if="$slots.default" class="flex flex-wrap items-center gap-2">
      <slot />
    </div>
  </header>
  <header
    v-else-if="!(inHub && !back)"
    class="m-page-header mb-5 flex flex-col gap-3 md:flex-row md:items-end md:justify-between"
  >
    <div class="min-w-0">
      <RouterLink
        v-if="back"
        :to="back"
        class="mb-1 inline-flex items-center gap-1 text-[12.5px] text-ink-3 hover:text-ink"
      >
        <ArrowLeft :size="14" />
        <span>{{ $t('common.back') }}</span>
      </RouterLink>
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h1 class="m-0 truncate text-[22px] font-semibold tracking-tight text-ink">{{ title }}</h1>
        <slot name="badge" />
      </div>
      <slot name="meta" />
    </div>
    <div v-if="$slots.default" class="flex flex-wrap items-center gap-2">
      <slot />
    </div>
  </header>
</template>
