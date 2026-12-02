<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NForm, NFormItem, NInput, NModal } from 'naive-ui'
import { systemApi } from '@/api/system'
import { isApiError } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { feedback, reportError } from '@/services/feedback'
import { meetsPasswordPolicy, passwordScore } from '@/utils/password'

// Sets a password for another administrator (POST /admins/{id}/reset-password).
// The server revokes every session of that administrator.

const props = defineProps<{
  show: boolean
  adminId: string | null
  username: string
  /** Shown above the form (e.g. right after creating an administrator). */
  intro?: string
  title?: string
}>()
const emit = defineEmits<{ 'update:show': [boolean]; done: [] }>()
const { t } = useI18n()
const auth = useAuthStore()

const password = ref('')
const confirm = ref('')
const errors = ref<Record<string, string>>({})
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (s) {
      password.value = ''
      confirm.value = ''
      errors.value = {}
    }
  },
)

const isSelf = computed(() => !!props.adminId && props.adminId === auth.me?.id)
const score = computed(() => passwordScore(password.value))

/** Random 20-character password covering all four character classes. */
function generate() {
  const sets = ['abcdefghijkmnopqrstuvwxyz', 'ABCDEFGHJKLMNPQRSTUVWXYZ', '23456789', '!#%+-=?_~']
  const all = sets.join('')
  const pick = (s: string) => {
    const buf = new Uint32Array(1)
    crypto.getRandomValues(buf)
    return s[buf[0]! % s.length]!
  }
  const chars = sets.map(pick)
  while (chars.length < 20) chars.push(pick(all))
  // Fisher–Yates shuffle with crypto randomness
  for (let i = chars.length - 1; i > 0; i--) {
    const buf = new Uint32Array(1)
    crypto.getRandomValues(buf)
    const j = buf[0]! % (i + 1)
    ;[chars[i], chars[j]] = [chars[j]!, chars[i]!]
  }
  password.value = chars.join('')
  confirm.value = password.value
}

async function submit() {
  const e: Record<string, string> = {}
  if (!meetsPasswordPolicy(password.value)) e.password = t('auth.passwordWeak')
  if (confirm.value !== password.value) e.confirm = t('auth.passwordMismatch')
  errors.value = e
  if (Object.keys(e).length || !props.adminId) return
  saving.value = true
  try {
    await systemApi.resetAdminPassword(props.adminId, password.value)
    feedback.success(t('adm.resetDone'))
    emit('done')
    emit('update:show', false)
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    else reportError(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title ?? t('adm.resetTitle', { name: username })"
    :mask-closable="!saving"
    style="width: min(480px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <div class="flex flex-col gap-3">
      <p v-if="intro" class="m-0 text-[13px] text-ink-2">{{ intro }}</p>
      <NAlert v-if="isSelf" type="warning" :show-icon="false">{{ t('adm.resetSelfWarn') }}</NAlert>
      <NForm label-placement="top" @submit.prevent="submit">
        <NFormItem :validation-status="errors.password ? 'error' : undefined" :feedback="errors.password">
          <template #label><FieldLabel :text="t('auth.newPassword')" :help="t('auth.passwordPolicy')" /></template>
          <div class="flex w-full flex-col gap-2">
            <div class="flex w-full gap-2">
              <NInput
                v-model:value="password"
                type="password"
                show-password-on="click"
                class="mono flex-1"
                :input-props="{ autocomplete: 'new-password' }"
              />
              <NButton secondary @click="generate">{{ t('adm.generate') }}</NButton>
            </div>
            <div class="grid grid-cols-4 gap-1" aria-hidden="true">
              <span
                v-for="i in 4"
                :key="i"
                class="h-1 rounded-full"
                :class="i <= score ? (score >= 3 ? 'bg-ok' : 'bg-warn') : 'bg-surface-3'"
              />
            </div>
          </div>
        </NFormItem>
        <NFormItem :label="t('auth.passwordConfirm')" :validation-status="errors.confirm ? 'error' : undefined" :feedback="errors.confirm">
          <NInput v-model:value="confirm" type="password" class="mono" :input-props="{ autocomplete: 'new-password' }" />
        </NFormItem>
        <div class="flex justify-end gap-2">
          <NButton :disabled="saving" @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
          <NButton type="primary" attr-type="submit" :loading="saving">{{ t('adm.resetPassword') }}</NButton>
        </div>
      </NForm>
    </div>
  </NModal>
</template>
