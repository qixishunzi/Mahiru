<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NForm, NFormItem, NInput, NSpin } from 'naive-ui'
import { isApiError } from '@/api/client'
import { invitesApi } from '@/api/users'
import { useUserAuthStore } from '@/stores/userAuth'
import { feedback } from '@/services/feedback'
import { errorMessage } from '@/utils/labels'
import { meetsPasswordPolicy } from '@/utils/password'
import AuthShell from '@/components/common/AuthShell.vue'
import TimeText from '@/components/common/TimeText.vue'

// /invite/:token — an invited person picks their user name, email and
// password; the link works once and until it expires.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const ua = useUserAuthStore()
const token = String(route.params.token ?? '')

const checking = ref(true)
const valid = ref(false)
const expiresAt = ref('')
const form = ref({ username: '', email: '', password: '', confirm: '' })
const errors = ref<Record<string, string>>({})
const loading = ref(false)
const error = ref('')

onMounted(async () => {
  try {
    const r = await invitesApi.check(token)
    valid.value = true
    expiresAt.value = r.expires_at
  } catch {
    valid.value = false
  } finally {
    checking.value = false
  }
})

function validate(): boolean {
  const e: Record<string, string> = {}
  const f = form.value
  const u = f.username.trim()
  if (u.length < 3 || u.length > 64 || /[\s@/]/.test(u)) e.username = t('usr.create.usernameRule')
  if (f.email.trim() && !f.email.includes('@')) e.email = t('usr.create.emailRule')
  if (!meetsPasswordPolicy(f.password)) e.password = t('auth.passwordWeak')
  if (f.confirm !== f.password) e.confirm = t('auth.passwordMismatch')
  errors.value = e
  return !Object.keys(e).length
}

async function submit() {
  if (loading.value) return
  error.value = ''
  if (!validate()) return
  loading.value = true
  try {
    const f = form.value
    const res = await invitesApi.accept(token, {
      username: f.username.trim(),
      email: f.email.trim() || undefined,
      password: f.password,
    })
    if (res?.csrf_token && res.user) {
      ua.adopt({ user: res.user, csrf_token: res.csrf_token, traffic_monitor: res.traffic_monitor })
      await router.replace({ name: 'user-home' })
      return
    }
    if (res?.logged_in || res?.csrf_token) {
      const u = await ua.fetchMe(true).catch(() => null)
      if (u) {
        await router.replace({ name: 'user-home' })
        return
      }
    }
    feedback.success(t('usr.created'))
    await router.replace({ name: 'user-login' })
  } catch (e) {
    if (isApiError(e) && e.status === 404) valid.value = false
    else if (isApiError(e) && e.details.length) errors.value = e.fieldErrors()
    else error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <AuthShell :title="t('invite.title')">
    <div v-if="checking" class="flex justify-center py-6"><NSpin size="small" /></div>
    <div v-else-if="!valid" class="py-2 text-[13.5px] text-ink-2">{{ t('invite.invalid') }}</div>
    <NForm v-else label-placement="top" @submit.prevent="submit">
      <p class="m-0 mb-4 text-[12.5px] text-ink-3">{{ t('invite.expires') }} <TimeText :value="expiresAt" mode="absolute" /></p>
      <NFormItem
        :label="t('auth.username')"
        required
        :validation-status="errors.username ? 'error' : undefined"
        :feedback="errors.username"
      >
        <NInput v-model:value="form.username" :input-props="{ autocomplete: 'username' }" />
      </NFormItem>
      <NFormItem :label="t('auth.email')" :validation-status="errors.email ? 'error' : undefined" :feedback="errors.email">
        <NInput v-model:value="form.email" :input-props="{ autocomplete: 'email', type: 'email' }" />
      </NFormItem>
      <NFormItem required :validation-status="errors.password ? 'error' : undefined" :feedback="errors.password">
        <template #label><FieldLabel :text="t('auth.password')" :help="t('auth.passwordPolicy')" /></template>
        <NInput v-model:value="form.password" type="password" show-password-on="click" :input-props="{ autocomplete: 'new-password' }" />
      </NFormItem>
      <NFormItem
        :label="t('auth.passwordConfirm')"
        required
        :validation-status="errors.confirm ? 'error' : undefined"
        :feedback="errors.confirm"
      >
        <NInput v-model:value="form.confirm" type="password" :input-props="{ autocomplete: 'new-password' }" />
      </NFormItem>
      <NAlert v-if="error" type="error" :show-icon="false" class="mb-4">{{ error }}</NAlert>
      <NButton type="primary" block attr-type="submit" :loading="loading">{{ t('invite.submit') }}</NButton>
    </NForm>
    <template #footer>
      {{ t('auth.haveAccount') }}
      <RouterLink :to="{ name: 'user-login' }" class="m-link">{{ t('auth.login') }}</RouterLink>
    </template>
  </AuthShell>
</template>
