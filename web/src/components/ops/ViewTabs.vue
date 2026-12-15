<script setup lang="ts">
import { NTab, NTabs } from 'naive-ui'

// Page-level view switcher (query-synced by the parent) rendered above tables.
withDefaults(
  defineProps<{
    modelValue: string
    tabs: { name: string; label: string }[]
    type?: 'line' | 'segment'
  }>(),
  { type: 'line' },
)
defineEmits<{ 'update:modelValue': [string] }>()
</script>

<template>
  <NTabs
    :value="modelValue"
    :type="type"
    size="small"
    :class="type === 'segment' ? 'm-sub-tabs mb-4' : 'mb-3'"
    :tabs-padding="0"
    @update:value="(v: string) => $emit('update:modelValue', v)"
  >
    <NTab v-for="tab in tabs" :key="tab.name" :name="tab.name" :tab="tab.label" />
  </NTabs>
</template>
