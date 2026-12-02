<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import TaskTable from '@/components/ops/TaskTable.vue'

const { t } = useI18n()
</script>

<template>
  <TaskTable :title="t('nav.items.tasks')" />
</template>
