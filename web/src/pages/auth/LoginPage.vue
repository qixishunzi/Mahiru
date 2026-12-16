<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NForm, NFormItem, NInput } from 'naive-ui'
import { KeyRound, LockKeyhole, UserRound } from '@lucide/vue'
import { publicApi } from '@/api'
import { isApiError } from '@/api/client'
import type { AdminMe, UserMe } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { useUserAuthStore } from '@/stores/userAuth'
import { errorMessage } from '@/utils/labels'
import AuthShell from '@/components/common/AuthShell.vue'
import TurnstileWidget from '@/components/common/TurnstileWidget.vue'

// One login page for administrators and users (POST /auth/login): the panel
// signs in whoever the name and password belong to and opens the admin
// console or the user center. Administrators with two-factor sign-in get a
// second step for the code.
type LoginAnswer = { kind: 'admin'; admin: AdminMe } | ({ kind: 'user' } & UserMe)

const { t } = useI18n()
const auth = useAuthStore()
const ua = useUserAuthStore()
const route = useRoute()
const router = useRouter()

const form = reactive({ username: '', password: '', totp_code: '', recovery_code: '' })
const step = ref<'password' | 'totp'>('password')
const useRecovery = ref(false)
const loading = ref(false)
const error = ref('')
const requestId = ref<string | null>(null)
const codeInput = ref<InstanceType<typeof NInput> | null>(null)
const captcha = ref<InstanceType<typeof TurnstileWidget> | null>(null)
const captchaOn = ref(false)
const captchaToken = ref('')

const redirect = computed(() => (typeof route.query.redirect === 'string' ? route.query.redirect : ''))
const totpInvalid = computed(
  () =>
    step.value === 'totp' &&
    (useRecovery.value ? !form.recovery_code.trim() : form.totp_code.trim().length < 6),
)

async function submit() {
  if (loading.value) return
  error.value = ''
  requestId.value = null
  if (!form.username || !form.password) return
  if (totpInvalid.value) return
  loading.value = true
  try {
    const v = await publicApi.post<LoginAnswer>(
      '/auth/login',
      {
        username: form.username.trim(),
        password: form.password,
        totp_code: step.value === 'totp' && !useRecovery.value ? form.totp_code.trim() : undefined,
        recovery_code: step.value === 'totp' && useRecovery.value ? form.recovery_code.trim() : undefined,
        captcha_token: captchaToken.value || undefined,
      },
      { silent401: true },
    )
    if (v.kind === 'admin') {
      auth.adopt(v.admin)
      await router.replace(redirect.value.startsWith('/admin') ? redirect.value : '/admin')
    } else {
      ua.adopt(v)
      await router.replace(redirect.value.startsWith('/user') ? redirect.value : '/user')
    }
  } catch (e) {
    // a token works once: every answer needs a fresh check
    captcha.value?.reset()
    if (isApiError(e) && e.code === 'totp_required') {
      step.value = 'totp'
      await nextTick()
      codeInput.value?.focus()
      return
    }
    error.value = isApiError(e) && e.code === 'unauthenticated' ? t('auth.invalidCredentials') : errorMessage(e)
    requestId.value = isApiError(e) ? e.requestId : null
  } finally {
    loading.value = false
  }
}

function back() {
  step.value = 'password'
  form.totp_code = ''
  form.recovery_code = ''
  error.value = ''
}
</script>

<template>
  <AuthShell :title="step === 'password' ? t('auth.login') : t('auth.totpStepTitle')">
    <NForm :show-label="false" :show-require-mark="false" size="large" @submit.prevent="submit">
      <template v-if="step === 'password'">
        <NFormItem :label="t('auth.username')">
          <NInput
            v-model:value="form.username"
            :placeholder="t('auth.usernamePlaceholder')"
            :input-props="{ autocomplete: 'username', name: 'username', 'aria-label': t('auth.username') }"
            autofocus
          >
            <template #prefix><UserRound :size="16" class="text-ink-3" /></template>
          </NInput>
        </NFormItem>
        <NFormItem :label="t('auth.password')">
          <NInput
            v-model:value="form.password"
            type="password"
            show-password-on="click"
            :placeholder="t('auth.passwordPlaceholder')"
            :input-props="{ autocomplete: 'current-password', name: 'password', 'aria-label': t('auth.password') }"
          >
            <template #prefix><LockKeyhole :size="16" class="text-ink-3" /></template>
          </NInput>
        </NFormItem>
      </template>
      <template v-else>
        <NFormItem v-if="!useRecovery" :label="t('auth.totpCode')">
          <NInput
            ref="codeInput"
            v-model:value="form.totp_code"
            :maxlength="6"
            class="mono"
            :input-props="{ autocomplete: 'one-time-code', inputmode: 'numeric', 'aria-label': t('auth.totpCode') }"
            placeholder="000000"
          >
            <template #prefix><KeyRound :size="16" class="text-ink-3" /></template>
          </NInput>
        </NFormItem>
        <NFormItem v-else :label="t('auth.recoveryCode')">
          <NInput
            v-model:value="form.recovery_code"
            class="mono"
            :placeholder="t('auth.recoveryCode')"
            :input-props="{ autocomplete: 'off', 'aria-label': t('auth.recoveryCode') }"
          />
        </NFormItem>
        <div class="-mt-2 mb-3 flex items-center justify-between text-[12.5px]">
          <a href="#" class="m-link" @click.prevent="useRecovery = !useRecovery">
            {{ useRecovery ? t('auth.useTotp') : t('auth.useRecovery') }}
          </a>
          <a href="#" class="text-ink-3 hover:text-ink" @click.prevent="back">{{ t('auth.backToPassword') }}</a>
        </div>
      </template>
      <NAlert v-if="error" type="error" :show-icon="false" class="mb-4">
        <div>{{ error }}</div>
        <div v-if="requestId" class="mono mt-1 text-[11.5px] opacity-75">{{ t('errors.requestId', { id: requestId }) }}</div>
      </NAlert>
      <TurnstileWidget ref="captcha" @enabled="(v: boolean) => (captchaOn = v)" @token="(v: string) => (captchaToken = v)" />
      <NButton
        type="primary"
        block
        size="large"
        attr-type="submit"
        :loading="loading"
        :disabled="!form.username || !form.password || totpInvalid || (captchaOn && !captchaToken)"
      >
        {{ loading ? t('auth.loggingIn') : t('auth.login') }}
      </NButton>
    </NForm>
  </AuthShell>
</template>
