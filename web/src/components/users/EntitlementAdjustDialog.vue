<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NInputNumber, NModal } from 'naive-ui'
import { usersApi } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'
import UnitInput from '@/components/resource/UnitInput.vue'

// Renew (days) or add traffic (bytes) to one entitlement.
const props = defineProps<{ show: boolean; mode: 'renew' | 'add-traffic'; entitlementId: string; label: string }>()
const emit = defineEmits<{ 'update:show': [boolean]; done: [] }>()
const { t } = useI18n()

const days = ref<number>(30)
const bytes = ref<number>(10 * 1024 ** 3)
const note = ref('')
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (s) {
      days.value = 30
      bytes.value = 10 * 1024 ** 3
      note.value = ''
    }
  },
)

const valid = computed(() => (props.mode === 'renew' ? days.value > 0 : bytes.value > 0))

async function submit() {
  if (!valid.value) return
  saving.value = true
  try {
    const n = note.value.trim() || undefined
    if (props.mode === 'renew') await usersApi.entitlementAction(props.entitlementId, 'renew', { days: days.value, note: n })
    else await usersApi.entitlementAction(props.entitlementId, 'add-traffic', { bytes: bytes.value, note: n })
    feedback.success(t('ent.done'))
    emit('done')
    emit('update:show', false)
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="mode === 'renew' ? t('ent.renewTitle') : t('ent.addTrafficTitle')"
    style="width: min(440px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <div class="mb-3 text-[13px] font-medium">{{ label }}</div>
    <template v-if="mode === 'renew'">
      <div class="mb-1 text-[13px]">{{ t('ent.renewDays') }}</div>
      <NInputNumber v-model:value="days" :min="1" :precision="0" class="w-full">
        <template #suffix><span class="text-ink-3">{{ t('common.days') }}</span></template>
      </NInputNumber>
    </template>
    <template v-else>
      <div class="mb-1 text-[13px]">{{ t('ent.addTrafficBytes') }}</div>
      <UnitInput v-model="bytes" kind="bytes" />
    </template>
    <div class="mb-1 mt-4 text-[13px]">{{ t('ent.note') }}</div>
    <NInput v-model:value="note" :maxlength="120" :placeholder="t('common.optional')" />
    <div class="mt-5 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
      <NButton type="primary" :loading="saving" :disabled="!valid" @click="submit">{{ t('common.confirm') }}</NButton>
    </div>
  </NModal>
</template>
