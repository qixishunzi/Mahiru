<script setup lang="ts">
import { NTooltip } from 'naive-ui'
import { CircleQuestionMark } from '@lucide/vue'

// A form label whose explanation sits behind a small "?" (hover or tap) instead
// of a line under the field, so forms stay short.
defineProps<{ text: string; help?: string }>()
</script>

<template>
  <span class="inline-flex items-center gap-1">
    <span>{{ text }}</span>
    <NTooltip v-if="help" trigger="hover" placement="top" :style="{ maxWidth: '320px' }">
      <template #trigger>
        <CircleQuestionMark :size="13" class="cursor-help text-ink-3" tabindex="0" :aria-label="help" @click.prevent />
      </template>
      {{ help }}
    </NTooltip>
  </span>
</template>
