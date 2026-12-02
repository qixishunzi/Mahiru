<script setup lang="ts">
import { computed } from 'vue'
import CopyText from './CopyText.vue'

const props = withDefaults(
  defineProps<{
    /** Text, or any value rendered as pretty JSON. */
    code: unknown
    maxHeight?: string
    copyable?: boolean
    wrap?: boolean
  }>(),
  { maxHeight: '420px', copyable: true, wrap: false },
)

const text = computed(() => {
  const c = props.code
  if (c === undefined || c === null) return ''
  if (typeof c === 'string') return c
  return JSON.stringify(c, null, 2)
})
</script>

<template>
  <div class="relative">
    <pre class="m-code m-0" :style="{ maxHeight, whiteSpace: wrap ? 'pre-wrap' : 'pre', overflowWrap: wrap ? 'anywhere' : 'normal' }">{{ text }}</pre>
    <div v-if="copyable && text" class="absolute right-2 top-2 rounded bg-surface/90">
      <CopyText :text="text" icon-only />
    </div>
  </div>
</template>
