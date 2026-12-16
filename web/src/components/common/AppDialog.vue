<script lang="ts">
// Shared stack of open AppDialogs so pressing Escape inside a nested modal
// only dismisses the top-most modal instead of also closing a parent drawer.
const openStack: symbol[] = []
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from 'vue'
import { NCard, NModal } from 'naive-ui'
import { useBreakpoint } from '@/composables/useBreakpoint'

// Keep NCard referenced so Naive UI's card styles are always bundled for preset="card" under inline-theme-disabled.
void NCard

// The one popup frame of the app: a centered card over the page (there are no
// side panels). The body scrolls; the footer stays visible.
const props = withDefaults(
  defineProps<{
    show: boolean
    title?: string
    /** px, or any CSS width; '100%' means as wide as the screen allows */
    width?: number | string
    maskClosable?: boolean
    /** Allow Escape to trigger close (defaults to true even when maskClosable is false). */
    closeOnEsc?: boolean
    /** Keep one height whatever the content (dialogs with tabs must not jump in size). */
    fixedHeight?: boolean
  }>(),
  { title: '', width: 640, maskClosable: true, closeOnEsc: true },
)
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { isMobile } = useBreakpoint()

const selfId = Symbol('AppDialog')
function pushSelf() {
  if (!openStack.includes(selfId)) openStack.push(selfId)
}
function removeSelf() {
  const idx = openStack.indexOf(selfId)
  if (idx !== -1) openStack.splice(idx, 1)
}

watch(
  () => props.show,
  (v) => {
    if (v) pushSelf()
    else removeSelf()
  },
  { immediate: true },
)
onBeforeUnmount(removeSelf)

function onEsc() {
  if (!props.closeOnEsc) return
  if (openStack[openStack.length - 1] !== selfId) return
  if (typeof document !== 'undefined') {
    const visibleModals = Array.from(document.querySelectorAll('.n-modal')).filter((el) => el.getClientRects().length > 0).length
    if (visibleModals > openStack.length) return
  }
  emit('update:show', false)
}

// the card body is a flex item (flex: 1), which would override a set height: `flex: none` makes it stick
const contentStyle = computed(() =>
  props.fixedHeight
    ? isMobile.value
      ? 'flex: none; height: calc(100vh - 150px); height: calc(100dvh - 150px); overflow-y: auto'
      : 'flex: none; height: calc(100vh - 200px); height: calc(100dvh - 200px); overflow-y: auto'
    : 'max-height: calc(100vh - 200px); max-height: calc(100dvh - 200px); overflow-y: auto',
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
    class="bg-surface"
    :title="title"
    :style="style"
    :mask-closable="maskClosable"
    :close-on-esc="false"
    :content-style="contentStyle"
    :segmented="{ content: true, footer: 'soft' }"
    @esc="onEsc"
    @update:show="emit('update:show', $event)"
  >
    <template v-if="$slots.header" #header><slot name="header" /></template>
    <template v-if="$slots['header-extra']" #header-extra><slot name="header-extra" /></template>
    <slot />
    <template v-if="$slots.footer" #footer><slot name="footer" /></template>
  </NModal>
</template>
