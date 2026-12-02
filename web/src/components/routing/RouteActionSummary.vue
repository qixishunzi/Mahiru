<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowRight, Ban } from '@lucide/vue'
import type { RouteAction } from '@/api/types'
import RefLink from '@/components/common/RefLink.vue'
import { enumLabel } from '@/utils/labels'
import { actionTarget } from './routingModel'

const props = defineProps<{ action: RouteAction | null | undefined }>()
const { t, te } = useI18n()

const type = computed(() => props.action?.type || 'direct')
const label = computed(() => (te(`route.action.${type.value}`) ? t(`route.action.${type.value}`) : type.value))
const target = computed(() => actionTarget(props.action))
</script>

<template>
  <span class="inline-flex min-w-0 flex-wrap items-center gap-1 text-[12.5px]">
    <Ban v-if="type === 'block'" :size="13" class="flex-none text-bad" />
    <ArrowRight v-else :size="13" class="flex-none text-ink-3" />
    <span class="font-medium" :class="type === 'block' ? 'text-bad' : 'text-ink'">{{ label }}</span>
    <template v-if="target && 'resource' in target">
      <RefLink v-for="id in target.ids.slice(0, 3)" :id="id" :key="id" :resource="target.resource" />
      <span v-if="target.ids.length > 3" class="text-ink-3">+{{ target.ids.length - 3 }}</span>
    </template>
    <span v-else-if="target" class="mono text-ink-2">{{ target.text }}</span>
    <span v-if="action?.strategy" class="text-ink-3">· {{ enumLabel(action.strategy) }}</span>
  </span>
</template>
