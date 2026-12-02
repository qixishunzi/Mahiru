<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import ResourcePage from '@/components/resource/ResourcePage.vue'

// Any resource from /meta/resources, e.g. /admin/r/core-instances. Used for
// references to resources without a dedicated page.
const route = useRoute()
const resource = computed(() => String(route.params.resource ?? ''))
</script>

<template>
  <ResourcePage :key="resource" :resource="resource" />
</template>
