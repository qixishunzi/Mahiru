<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NModal } from 'naive-ui'
import CopyText from '@/components/common/CopyText.vue'

// Shows a freshly issued secret exactly once. The modal can only be closed
// explicitly so the plaintext is not dismissed by accident.
defineProps<{ show: boolean; token: string; title?: string; name?: string }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title ?? t('tok.revealTitle')"
    :mask-closable="false"
    :close-on-esc="false"
    :closable="false"
    style="width: min(560px, calc(100vw - 32px))"
  >
    <div class="flex flex-col gap-4">
      <NAlert type="warning" :show-icon="true">{{ t('tok.revealWarn') }}</NAlert>
      <div v-if="name" class="text-[13px] text-ink-2">{{ name }}</div>
      <div class="rounded-md border border-line bg-surface-2 px-3 py-2.5">
        <CopyText :text="token" class="w-full" />
      </div>
      <div>
        <div class="m-eyebrow mb-1">{{ t('tok.usage') }}</div>
        <code class="mono block break-all rounded-md border border-line bg-surface-2 px-3 py-2 text-[12px] text-ink-2">
          Authorization: Bearer {{ token }}
        </code>
      </div>
      <div class="flex justify-end">
        <NButton type="primary" @click="emit('update:show', false)">{{ t('tok.revealConfirm') }}</NButton>
      </div>
    </div>
  </NModal>
</template>
