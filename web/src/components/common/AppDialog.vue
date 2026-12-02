<script setup lang="ts">
import { computed } from 'vue'
import { NModal } from 'naive-ui'
import { useBreakpoint } from '@/composables/useBreakpoint'

// The one popup frame of the app: a centered card over the page (there are no
// side panels). The body scrolls; the footer stays visible.
const props = withDefaults(
  defineProps<{
    show: boolean
    title?: string
    /** px, or any CSS width; '100%' means as wide as the screen allows */
    width?: number | string
    maskClosable?: boolean
    /** Keep one height whatever the content (dialogs with tabs must not jump in size). */
    fixedHeight?: boolean
  }>(),
  { title: '', width: 640, maskClosable: true },
)
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { isMobile } = useBreakpoint()

// the card body is a flex item (flex: 1), which would override a set height: `flex: none` makes it stick
const contentStyle = computed(() =>
  props.fixedHeight
    ? { flex: 'none', height: isMobile.value ? 'calc(100dvh - 150px)' : 'calc(100vh - 200px)', overflowY: 'auto' as const }
    : { maxHeight: 'calc(100vh - 200px)', overflowY: 'auto' as const },
)
const style = computed(() => {
  const w = props.width
  if (isMobile.value || w === '100%') return { width: 'calc(100vw - 16px)' }
  return { width: typeof w === 'number' ? `min(${w}px, calc(100vw - 32px))` : w }
})
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title"
    :style="style"
    :mask-closable="maskClosable"
    :close-on-esc="maskClosable"
    :content-style="contentStyle"
    :segmented="{ content: true, footer: 'soft' }"
    @update:show="emit('update:show', $event)"
  >
    <template v-if="$slots.header" #header><slot name="header" /></template>
    <template v-if="$slots['header-extra']" #header-extra><slot name="header-extra" /></template>
    <slot />
    <template v-if="$slots.footer" #footer><slot name="footer" /></template>
  </NModal>
</template>
