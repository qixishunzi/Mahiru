<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'

// A read-only log box: plain lines, monospace, oldest at the top. It stays
// pinned to the newest line unless the reader has scrolled up to look at
// something older.
const props = defineProps<{ lines: string[] }>()

const box = ref<HTMLPreElement | null>(null)
let pinned = true

function onScroll() {
  const el = box.value
  if (el) pinned = el.scrollHeight - el.scrollTop - el.clientHeight < 24
}

watch(
  () => props.lines,
  async () => {
    if (!pinned) return
    await nextTick()
    const el = box.value
    if (el) el.scrollTop = el.scrollHeight
  },
  { immediate: true },
)
</script>

<template>
  <pre
    ref="box"
    class="m-logbox m-0 h-[65vh] min-h-[280px] overflow-auto whitespace-pre-wrap break-all px-4 py-3 text-[12px] leading-[1.65]"
    tabindex="0"
    @scroll="onScroll"
  ><template v-for="(l, i) in lines" :key="i">{{ l }}
</template></pre>
</template>

<style scoped>
.m-logbox {
  font-family: var(--font-mono);
  background: var(--m-surface-2);
  color: var(--m-text);
  border-top: 1px solid var(--m-border);
}
</style>
