<script setup lang="ts">
import { NTab, NTabs } from 'naive-ui'

// Page-level view switcher (query-synced by the parent) rendered above tables.
defineProps<{ modelValue: string; tabs: { name: string; label: string }[] }>()
defineEmits<{ 'update:modelValue': [string] }>()
</script>

<template>
  <NTabs
    :value="modelValue"
    type="line"
    size="small"
    class="mb-3"
    :tabs-padding="0"
    @update:value="(v: string) => $emit('update:modelValue', v)"
  >
    <NTab v-for="tab in tabs" :key="tab.name" :name="tab.name" :tab="tab.label" />
  </NTabs>
</template>
