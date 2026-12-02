<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NButton, NModal } from 'naive-ui'
import type { Node } from '@/api/types'
import NodeSharePanel from './NodeSharePanel.vue'

defineProps<{ show: boolean; node: Node | null }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('node.shareTitle', { name: node?.name ?? '' })"
    style="width: min(480px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <NodeSharePanel v-if="show" :node="node" />
    <div class="mt-3 flex justify-end">
      <NButton @click="emit('update:show', false)">{{ t('common.close') }}</NButton>
    </div>
  </NModal>
</template>
