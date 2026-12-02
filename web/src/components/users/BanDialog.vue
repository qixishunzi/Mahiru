<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NModal } from 'naive-ui'
import type { User } from '@/api/types'
import { usersApi } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'

const props = defineProps<{
  show: boolean
  user: User
  /** Whether the users resource declares `banned_reason` (otherwise it is not sent). */
  hasReasonField: boolean
}>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [User] }>()
const { t } = useI18n()

const reason = ref('')
const saving = ref(false)
watch(
  () => props.show,
  (s) => {
    if (s) reason.value = props.user.banned_reason ?? ''
  },
)

async function submit() {
  saving.value = true
  try {
    const patch: Record<string, unknown> = { status: 'banned' }
    if (props.hasReasonField) patch.banned_reason = reason.value.trim()
    const saved = await usersApi.update(props.user.id, patch)
    feedback.success(t('usr.done.statusChanged'))
    emit('saved', saved)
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
    :title="t('usr.banTitle')"
    style="width: min(480px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    
    <template v-if="hasReasonField">
      <div class="mb-1 text-[13px]">{{ t('usr.banReason') }}</div>
      <NInput v-model:value="reason" type="textarea" :rows="3" :maxlength="255" show-count />
    </template>
    <div class="mt-5 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
      <NButton type="error" :loading="saving" @click="submit">{{ t('usr.actions.ban') }}</NButton>
    </div>
  </NModal>
</template>
