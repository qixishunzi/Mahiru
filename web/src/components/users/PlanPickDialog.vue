<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NModal } from 'naive-ui'
import RefSelect from '@/components/resource/RefSelect.vue'

// Picks a plan for the "assign plan" batch action.
const props = defineProps<{ show: boolean; count: number }>()
const emit = defineEmits<{ 'update:show': [boolean]; pick: [string] }>()
const { t } = useI18n()

const planId = ref<string | null>(null)
watch(
  () => props.show,
  (s) => {
    if (s) planId.value = null
  },
)
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('usr.batch.assignPlan')"
    style="width: min(460px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <p class="m-0 mb-3 text-[12.5px] text-ink-2">{{ t('usr.batch.assignHint', { n: count }) }}</p>
    <RefSelect v-model="planId" resource="plans" :filters="{ status: 'active' }" />
    <div class="mt-5 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
      <NButton type="primary" :disabled="!planId" @click="planId && emit('pick', planId)">{{ t('ent.assign') }}</NButton>
    </div>
  </NModal>
</template>
