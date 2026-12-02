<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NModal } from 'naive-ui'
import { usersApi } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'
import { meetsPasswordPolicy } from '@/utils/password'
import PasswordField from './PasswordField.vue'

const props = defineProps<{ show: boolean; userId: string; username: string }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()

const password = ref('')
const saving = ref(false)
watch(
  () => props.show,
  (s) => {
    if (s) password.value = ''
  },
)

async function submit() {
  if (!meetsPasswordPolicy(password.value)) return
  saving.value = true
  try {
    await usersApi.resetPassword(props.userId, password.value)
    feedback.success(t('usr.done.resetPassword'))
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
    :title="t('usr.resetPasswordTitle')"
    style="width: min(460px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <div class="mb-3 text-[13px] text-ink-2">
      <span class="font-medium text-ink">{{ username }}</span>
    </div>
    <div class="mb-1 text-[13px]">{{ t('usr.newPassword') }}</div>
    <PasswordField v-model="password" />
    <div class="mt-5 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
      <NButton type="primary" :loading="saving" :disabled="!meetsPasswordPolicy(password)" @click="submit">
        {{ t('usr.actions.resetPassword') }}
      </NButton>
    </div>
  </NModal>
</template>
