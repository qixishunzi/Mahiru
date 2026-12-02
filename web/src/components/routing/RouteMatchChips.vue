<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RouteMatch } from '@/api/types'
import RefLink from '@/components/common/RefLink.vue'
import { matchChips } from './routingModel'

const props = withDefaults(defineProps<{ match: RouteMatch | null | undefined; max?: number }>(), { max: 4 })
const { t } = useI18n()

const chips = computed(() => matchChips(props.match))
const shown = computed(() => chips.value.slice(0, props.max))
</script>

<template>
  <span v-if="!chips.length" class="text-[12px] italic text-ink-3">{{ t('route.matchAll') }}</span>
  <span v-else class="inline-flex flex-wrap items-center gap-1">
    <span v-for="c in shown" :key="c.field" class="m-chip" :title="c.values.join(', ')">
      <span class="text-ink-3">{{ t(`route.match.${c.field}`) }}</span>
      <template v-if="c.ref">
        <RefLink :id="c.values[0]" :resource="c.ref" :link="false" />
        <span v-if="c.values.length > 1" class="text-ink-3">+{{ c.values.length - 1 }}</span>
      </template>
      <template v-else>
        <span class="mono text-ink">{{ c.values[0] }}</span>
        <span v-if="c.values.length > 1" class="text-ink-3">+{{ c.values.length - 1 }}</span>
      </template>
    </span>
    <span v-if="chips.length > shown.length" class="text-[11.5px] text-ink-3">+{{ chips.length - shown.length }}</span>
  </span>
</template>

<style scoped>
.m-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 260px;
  height: 20px;
  padding: 0 6px;
  border-radius: 4px;
  border: 1px solid var(--m-border);
  background: var(--m-surface-2);
  font-size: 11.5px;
  white-space: nowrap;
  overflow: hidden;
}
</style>
