<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, Copy } from '@lucide/vue'
import { copyText } from '@/utils/browser'
import { feedback } from '@/services/feedback'

const props = withDefaults(
  defineProps<{
    text: string
    /** What is shown; defaults to text. */
    display?: string
    mono?: boolean
    /** Truncate with ellipsis instead of wrapping. */
    truncate?: boolean
    /** Render only the copy button. */
    iconOnly?: boolean
  }>(),
  { mono: true, truncate: false, iconOnly: false },
)
const { t } = useI18n()
const done = ref(false)

async function copy() {
  const ok = await copyText(props.text)
  if (ok) {
    done.value = true
    feedback.success(t('common.copied'))
    setTimeout(() => (done.value = false), 1500)
  } else {
    feedback.error(t('common.copyFailed'))
  }
}
</script>

<template>
  <span class="inline-flex max-w-full items-center gap-1.5 align-middle">
    <span
      v-if="!iconOnly"
      :class="[mono ? 'mono' : '', truncate ? 'truncate' : 'break-all', 'select-all min-w-0']"
      :title="truncate ? text : undefined"
      >{{ display ?? text }}</span
    >
    <button
      type="button"
      class="inline-flex h-6 w-6 flex-none items-center justify-center rounded text-ink-3 hover:bg-surface-2 hover:text-ink"
      :aria-label="t('common.copy')"
      :title="t('common.copy')"
      @click.stop="copy"
    >
      <Check v-if="done" :size="14" class="text-ok" />
      <Copy v-else :size="14" />
    </button>
  </span>
</template>
