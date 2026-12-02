<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NModal, NQrCode } from 'naive-ui'
import { useUiStore } from '@/stores/ui'
import CopyText from './CopyText.vue'

defineProps<{
  show: boolean
  text: string
  title?: string
}>()
defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()
const ui = useUiStore()
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title ?? t('common.qrCode')"
    style="width: min(420px, calc(100vw - 32px))"
    :bordered="false"
    @update:show="$emit('update:show', $event)"
  >
    <div class="flex flex-col items-center gap-4">
      <div class="rounded-lg border border-line bg-white p-3">
        <NQrCode :value="text" :size="248" :padding="0" color="#1b1a17" background-color="#ffffff" error-correction-level="M" />
      </div>
      <div class="w-full rounded-md border border-line bg-surface-2 px-3 py-2 text-[12px]" :class="ui.isDark ? '' : ''">
        <CopyText :text="text" />
      </div>
    </div>
  </NModal>
</template>
