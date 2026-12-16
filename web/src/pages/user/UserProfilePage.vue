<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput } from 'naive-ui'
import { ExternalLink, RefreshCw, Send } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import { isApiError } from '@/api/client'
import type { TelegramBindCode } from '@/api/types'
import { useUserAuthStore } from '@/stores/userAuth'
import { feedback, reportError } from '@/services/feedback'
import { meetsPasswordPolicy } from '@/utils/password'
import PageHeader from '@/components/common/PageHeader.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import CopyText from '@/components/common/CopyText.vue'
import AvatarPickerField from '@/components/common/AvatarPickerField.vue'
import { userSelfAvatarUrl } from '@/components/common/AccountAvatar.vue'

const { t } = useI18n()
const ua = useUserAuthStore()
const user = computed(() => ua.user)
const myAvatarSrc = computed(() => userSelfAvatarUrl(user.value?.avatar_version))

const pw = ref({ current: '', next: '', confirm: '' })
const pwErrors = ref<Record<string, string>>({})
const pwSaving = ref(false)

async function changePassword() {
  if (pwSaving.value) return
  const e: Record<string, string> = {}
  if (!pw.value.current) e.current_password = t('common.required')
  if (!meetsPasswordPolicy(pw.value.next)) e.new_password = t('auth.passwordWeak')
  if (pw.value.next !== pw.value.confirm) e.confirm = t('auth.passwordMismatch')
  pwErrors.value = e
  if (Object.keys(e).length) return
  pwSaving.value = true
  try {
    await ucApi.changePassword(pw.value.current, pw.value.next)
    feedback.success(t('uc.profile.passwordChangedRelogin'))
    pw.value = { current: '', next: '', confirm: '' }
  } catch (err) {
    if (isApiError(err) && err.details.length) pwErrors.value = err.fieldErrors()
    else reportError(err)
  } finally {
    pwSaving.value = false
  }
}

const bind = ref<TelegramBindCode | null>(null)
const binding = ref(false)
const tgRefreshing = ref(false)
async function generateCode() {
  if (binding.value) return
  binding.value = true
  try {
    bind.value = await ucApi.telegramBindCode()
  } catch (e) {
    reportError(e)
  } finally {
    binding.value = false
  }
}
async function refreshTelegramStatus() {
  if (tgRefreshing.value) return
  tgRefreshing.value = true
  try {
    await ua.fetchMe(true)
    if (user.value?.telegram_id) bind.value = null
  } catch (e) {
    reportError(e)
  } finally {
    tgRefreshing.value = false
  }
}
const command = computed(() => bind.value?.command || (bind.value ? `/start ${bind.value.code}` : ''))
const botHandle = computed(() => (bind.value?.bot_name ? `@${bind.value.bot_name.replace(/^@/, '')}` : ''))
</script>

<template>
  <div>
    <PageHeader :title="t('uc.profile.title')" />
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <section class="m-panel p-5">
        <h2 class="m-0 mb-4 text-[15px] font-semibold">{{ t('uc.profile.account') }}</h2>
        <div v-if="user" class="mb-4 border-b border-line pb-4">
          <AvatarPickerField
            :username="user.username"
            :src="myAvatarSrc"
            :has-custom="!!user.avatar_version"
            :upload-fn="ucApi.uploadAvatar"
            :url-fn="ucApi.avatarFromUrl"
            :reset-fn="ucApi.resetAvatar"
            :reload-fn="() => ua.fetchMe(true)"
          />
        </div>
        <dl v-if="user" class="m-kv">
          <dt>{{ t('auth.username') }}</dt>
          <dd class="font-medium">{{ user.username }}</dd>
          <dt>{{ t('auth.email') }}</dt>
          <dd>{{ user.email || '—' }}</dd>
          <dt>{{ t('uc.profile.status') }}</dt>
          <dd><StatusTag :value="user.status" /></dd>
          <dt>{{ t('uc.profile.memberSince') }}</dt>
          <dd><TimeText :value="user.created_at" mode="date" /></dd>
          <dt>{{ t('uc.profile.lastLogin') }}</dt>
          <dd><TimeText :value="user.last_login_at" /></dd>
        </dl>
      </section>

      <section class="m-panel p-5">
        <h2 class="m-0 mb-4 text-[15px] font-semibold">{{ t('uc.profile.security') }}</h2>
        <NForm label-placement="top" @submit.prevent="changePassword">
          <NFormItem
            :label="t('auth.currentPassword')"
            :validation-status="pwErrors.current_password ? 'error' : undefined"
            :feedback="pwErrors.current_password"
          >
            <NInput
              v-model:value="pw.current"
              type="password"
              show-password-on="click"
              :input-props="{ autocomplete: 'current-password' }"
            />
          </NFormItem>
          <NFormItem :validation-status="pwErrors.new_password ? 'error' : undefined" :feedback="pwErrors.new_password">
            <template #label><FieldLabel :text="t('auth.newPassword')" :help="t('auth.passwordPolicy')" /></template>
            <NInput v-model:value="pw.next" type="password" show-password-on="click" :input-props="{ autocomplete: 'new-password' }" />
          </NFormItem>
          <NFormItem
            :label="t('auth.passwordConfirm')"
            :validation-status="pwErrors.confirm ? 'error' : undefined"
            :feedback="pwErrors.confirm"
          >
            <NInput v-model:value="pw.confirm" type="password" show-password-on="click" :input-props="{ autocomplete: 'new-password' }" />
          </NFormItem>
          <NButton type="primary" attr-type="submit" :loading="pwSaving">{{ t('auth.changePassword') }}</NButton>
        </NForm>
      </section>

      <section class="m-panel p-5 lg:col-span-2">
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 class="m-0 text-[15px] font-semibold">{{ t('uc.profile.telegram') }}</h2>
          <StatusTag
            :value="user?.telegram_id ? 'active' : 'disabled'"
            :label="user?.telegram_id ? t('uc.profile.telegramBound', { id: user.telegram_id }) : t('uc.profile.telegramNotBound')"
          />
        </div>
        <div v-if="bind" class="mb-4 flex flex-col gap-3 rounded-md border border-line bg-surface-2 p-4">
          <template v-if="bind.link">
            <div class="text-[13px] text-ink-2">{{ t('uc.profile.openLink') }}</div>
            <a :href="bind.link" target="_blank" rel="noopener" class="m-link inline-flex items-center gap-1.5 text-[14px] font-medium">
              <ExternalLink :size="14" />{{ t('uc.profile.openInTelegram') }}
            </a>
            <div class="text-[12.5px] text-ink-3">{{ t('uc.profile.orSend') }}</div>
          </template>
          <div v-else class="text-[13px] text-ink-2">{{ t('uc.profile.sendCommand') }}</div>
          <div class="text-[15px]"><CopyText :text="command" /></div>
          <div class="flex flex-wrap gap-x-5 gap-y-1 text-[12.5px]">
            <span v-if="botHandle">
              <span class="text-ink-3">{{ t('uc.profile.botName') }}</span>
              <span class="mono ml-1.5 text-ink">{{ botHandle }}</span>
            </span>
            <span v-else class="text-warn">{{ t('uc.profile.botNotConfigured') }}</span>
            <span class="text-ink-3">
              <i18n-t keypath="uc.profile.codeExpires" scope="global">
                <template #time><TimeText :value="bind.expires_at" /></template>
              </i18n-t>
            </span>
          </div>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <NButton :loading="binding" secondary @click="generateCode">
            <template #icon><Send :size="15" /></template>
            {{ bind ? t('uc.profile.regenerate') : t('uc.profile.generateCode') }}
          </NButton>
          <NButton :loading="tgRefreshing" secondary @click="refreshTelegramStatus">
            <template #icon><RefreshCw :size="14" /></template>
            {{ t('common.refresh') }}
          </NButton>
        </div>
      </section>
    </div>
  </div>
</template>
