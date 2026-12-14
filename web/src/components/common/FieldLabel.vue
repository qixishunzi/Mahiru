<script setup lang="ts">
import { ref } from 'vue'
import { NTooltip } from 'naive-ui'
import { CircleQuestionMark } from '@lucide/vue'

// A form label whose explanation sits behind a small "?" (hover, tap, or keyboard Tab focus)
// instead of a line under the field, so forms stay short.
defineProps<{ text: string; help?: string }>()
const focused = ref(false)
</script>

<template>
  <span class="inline-flex items-center gap-1">
    <span>{{ text }}</span>
    <NTooltip v-if="help" trigger="hover" :show="focused ? true : undefined" placement="top" :style="{ maxWidth: '320px' }">
      <template #trigger>
        <CircleQuestionMark
          :size="13"
          class="cursor-help text-ink-3"
          tabindex="0"
          :aria-label="help"
          @focus="focused = true"
          @blur="focused = false"
          @keydown.esc="focused = false"
          @click.prevent
        />
      </template>
      {{ help }}
    </NTooltip>
  </span>
</template>
