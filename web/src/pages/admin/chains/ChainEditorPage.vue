<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import ChainPicker from '@/components/chains/ChainPicker.vue'
import ChainEditorView from '@/components/chains/ChainEditorView.vue'

// /admin/forward/editor/:id? — without an id a chain picker is shown.
const route = useRoute()
const chainId = computed(() => (typeof route.params.id === 'string' ? route.params.id : ''))
</script>

<template>
  <ChainEditorView v-if="chainId" :key="chainId" :chain-id="chainId" />
  <ChainPicker v-else />
</template>
