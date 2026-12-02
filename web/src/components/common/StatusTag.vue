<script setup lang="ts">
import { computed } from 'vue'
import { enumLabel } from '@/utils/labels'
import { toneOf, type Tone } from '@/utils/status'

const props = withDefaults(
  defineProps<{
    value: string | null | undefined
    field?: string
    /** Overrides the automatic tone. */
    tone?: Tone
    label?: string
    dot?: boolean
  }>(),
  { dot: true },
)

const tone = computed<Tone>(() => props.tone ?? toneOf(props.value))
const text = computed(() => props.label ?? (enumLabel(props.value, props.field) || '—'))
</script>

<template>
  <span :class="['m-status', `m-status--${tone}`]">
    <span v-if="dot" class="m-status__dot" />
    <span class="truncate">{{ text }}</span>
  </span>
</template>

<style scoped>
.m-status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  height: 22px;
  padding: 0 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 500;
  line-height: 1;
  white-space: nowrap;
  border: 1px solid transparent;
}
.m-status__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
  flex: none;
}
.m-status--ok {
  color: var(--m-success);
  background: var(--m-success-soft);
}
.m-status--warn {
  color: var(--m-warning);
  background: var(--m-warning-soft);
}
.m-status--bad {
  color: var(--m-danger);
  background: var(--m-danger-soft);
}
.m-status--info {
  color: var(--m-info);
  background: var(--m-info-soft);
}
.m-status--brand {
  color: var(--m-brand-ink);
  background: var(--m-brand-soft);
}
.m-status--muted {
  color: var(--m-text-2);
  background: var(--m-surface-2);
  border-color: var(--m-border);
}
</style>
