<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, h, nextTick, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { NAlert, NButton, NDataTable, NForm, NFormItem, NInput, NQrCode, type DataTableColumns } from 'naive-ui'
import { Download, ExternalLink, RefreshCw, Send, ShieldCheck } from '@lucide/vue'
import { adminApi } from '@/api'
import { isApiError } from '@/api/client'
import { systemApi } from '@/api/system'
import type { AdminSession, TelegramBindCode, TotpSetup } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { useAsync } from '@/composables/useAsync'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { downloadText } from '@/utils/browser'
import { meetsPasswordPolicy } from '@/utils/password'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import CopyText from '@/components/common/CopyText.vue'
import AvatarPickerField from '@/components/common/AvatarPickerField.vue'
import { adminSelfAvatarUrl } from '@/components/common/AccountAvatar.vue'
import { stackColumns } from '@/utils/stackColumns'
import { useBreakpoint } from '@/composables/useBreakpoint'

const { t } = useI18n()
const { isMobile } = useBreakpoint()
const auth = useAuthStore()
const route = useRoute()
const me = computed(() => auth.me)
const myAvatarSrc = computed(() => adminSelfAvatarUrl(me.value?.avatar_version))

// --- password -------------------------------------------------------------
const pw = reactive({ current: '', next: '', confirm: '' })
const pwErrors = ref<Record<string, string>>({})
const pwSaving = ref(false)

async function changePassword() {
  if (pwSaving.value) return
  const e: Record<string, string> = {}
  if (!pw.current) e.current_password = t('common.required')
  if (!meetsPasswordPolicy(pw.next)) e.new_password = t('auth.passwordWeak')
  if (pw.next !== pw.confirm) e.confirm = t('auth.passwordMismatch')
  pwErrors.value = e
  if (Object.keys(e).length) return
  pwSaving.value = true
  try {
    await adminApi.post('/auth/password', { current_password: pw.current, new_password: pw.next })
    feedback.success(t('auth.passwordChanged'))
    pw.current = pw.next = pw.confirm = ''
    void sessions.run()
  } catch (err) {
    if (isApiError(err) && err.details.length) pwErrors.value = err.fieldErrors()
    else reportError(err)
  } finally {
    pwSaving.value = false
  }
}

// --- TOTP -------------------------------------------------------------------
const totpSetup = ref<TotpSetup | null>(null)
const totpCode = ref('')
const totpBusy = ref(false)
const recovery = ref<string[] | null>(null)
const disableForm = reactive({ password: '', code: '' })

async function startTotp() {
  if (totpBusy.value) return
  totpBusy.value = true
  try {
    totpSetup.value = await adminApi.post<TotpSetup>('/auth/totp/setup', {})
    totpCode.value = ''
  } catch (e) {
    reportError(e)
  } finally {
    totpBusy.value = false
  }
}

async function enableTotp() {
  if (totpBusy.value || totpCode.value.trim().length < 6) return
  totpBusy.value = true
  try {
    const r = await adminApi.post<{ recovery_codes: string[] }>(
      '/auth/totp/enable',
      { code: totpCode.value.trim() },
      { silent401: true },
    )
    recovery.value = r.recovery_codes ?? []
    totpSetup.value = null
    await auth.fetchMe(true)
    feedback.success(t('auth.totpEnabled'))
  } catch (e) {
    reportError(e)
  } finally {
    totpBusy.value = false
  }
}

async function disableTotp() {
  if (totpBusy.value || !disableForm.password || disableForm.code.trim().length !== 6) return
  const ok = await confirmDialog({ content: t('auth.totpDisableHint'), danger: true })
  if (!ok) return
  totpBusy.value = true
  try {
    await adminApi.post(
      '/auth/totp/disable',
      { password: disableForm.password, code: disableForm.code.trim() },
      { silent401: true },
    )
    disableForm.password = disableForm.code = ''
    recovery.value = null
    await auth.fetchMe(true)
    feedback.success(t('auth.totpDisabled'))
  } catch (e) {
    reportError(e)
  } finally {
    totpBusy.value = false
  }
}

function downloadRecovery() {
  if (recovery.value) downloadText(`mahiru-recovery-codes-${me.value?.username ?? 'admin'}.txt`, recovery.value.join('\n') + '\n')
}

// --- Telegram bind ---------------------------------------------------------
const tgCode = ref<TelegramBindCode | null>(null)
const tgBusy = ref(false)
const tgRefreshing = ref(false)

async function generateTelegramBind() {
  tgBusy.value = true
  try {
    tgCode.value = await systemApi.telegramBindCode()
  } catch (e) {
    reportError(e)
  } finally {
    tgBusy.value = false
  }
}

async function refreshTelegramStatus() {
  tgRefreshing.value = true
  try {
    await auth.fetchMe(true)
    if (me.value?.telegram_id) tgCode.value = null
  } catch (e) {
    reportError(e)
  } finally {
    tgRefreshing.value = false
  }
}

// --- sessions --------------------------------------------------------------
const sessions = useAsync(() => adminApi.get<AdminSession[] | null>('/auth/sessions').then((v) => v ?? []))
const revokingIds = reactive<Record<string, boolean>>({})

async function revoke(s: AdminSession) {
  if (revokingIds[s.id]) return
  const ok = await confirmDialog({ content: t('profile.confirmRevokeSession'), danger: true })
  if (!ok) return
  revokingIds[s.id] = true
  try {
    await adminApi.del(`/auth/sessions/${encodeURIComponent(s.id)}`)
    feedback.success(t('auth.sessionRevoked'))
    void sessions.run()
  } catch (e) {
    reportError(e)
  } finally {
    delete revokingIds[s.id]
  }
}

const sessionColumns = computed<DataTableColumns<AdminSession>>(() => [
  {
    key: 'user_agent',
    title: t('fields.user_agent'),
    minWidth: 240,
    render: (s) =>
      h('div', { class: 'flex flex-col' }, [
        h('span', { class: 'truncate text-[13px]', title: s.user_agent }, s.user_agent || '—'),
        s.current ? h('span', { class: 'mt-0.5' }, [h(StatusTag, { value: 'active', label: t('auth.sessionCurrent') })]) : null,
      ]),
  },
  { key: 'ip', title: t('fields.ip'), width: 150, render: (s) => h('span', { class: 'mono' }, s.ip || '—') },
  { key: 'last_seen_at', title: t('fields.last_seen_at'), width: 150, render: (s) => h(TimeText, { value: s.last_seen_at }) },
  { key: 'expires_at', title: t('fields.expires_at'), width: 150, render: (s) => h(TimeText, { value: s.expires_at }) },
  {
    key: 'actions',
    title: '',
    width: 90,
    render: (s) =>
      s.current
        ? null
        : h(
            NButton,
            {
              size: 'tiny',
              secondary: true,
              type: 'error',
              loading: !!revokingIds[s.id],
              disabled: !!revokingIds[s.id],
              onClick: () => revoke(s),
            },
            () => t('auth.revoke'),
          ),
  },
])

onMounted(async () => {
  if (route.hash) {
    await nextTick()
    document.querySelector(route.hash)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }
})
</script>

<template>
  <div>
    <PageHeader :title="t('nav.items.profile')" />
    <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <section class="m-panel p-5">
        <h2 class="m-0 mb-4 text-[15px] font-semibold">{{ t('auth.accountInfo') }}</h2>
        <div v-if="me" class="mb-4 border-b border-line pb-4">
          <AvatarPickerField
            :username="me.username"
            :src="myAvatarSrc"
            :has-custom="!!me.avatar_version"
            :upload-fn="systemApi.uploadAvatar"
            :url-fn="systemApi.avatarFromUrl"
            :reset-fn="systemApi.resetAvatar"
            :reload-fn="() => auth.fetchMe(true)"
          />
        </div>
        <dl v-if="me" class="m-kv">
          <dt>{{ t('auth.username') }}</dt>
          <dd class="font-medium">{{ me.username }}</dd>
          <dt>{{ t('fields.email') }}</dt>
          <dd>{{ me.email || '—' }}</dd>
          <dt>{{ t('auth.role') }}</dt>
          <dd>{{ me.role || t('auth.roleAdmin') }}</dd>
          <dt>Telegram</dt>
          <dd>
            <span v-if="me.telegram_id" class="mono">{{ me.telegram_id }}</span>
            <span v-else class="text-ink-3">{{ t('usr.telegramUnbound') }}</span>
          </dd>
          <dt>{{ t('auth.lastLogin') }}</dt>
          <dd><TimeText :value="me.last_login_at" mode="both" /></dd>
          <dt>{{ t('fields.last_login_ip') }}</dt>
          <dd class="mono">{{ me.last_login_ip || '—' }}</dd>
          <dt>{{ t('auth.twoFactor') }}</dt>
          <dd>
            <StatusTag
              :value="me.totp_enabled ? 'active' : 'disabled'"
              :label="me.totp_enabled ? t('auth.totpEnabled') : t('auth.totpDisabled')"
            />
          </dd>
        </dl>
      </section>

      <section class="m-panel p-5">
        <h2 class="m-0 mb-4 text-[15px] font-semibold">{{ t('auth.changePassword') }}</h2>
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

      <section id="totp" class="m-panel p-5 xl:col-span-2">
        <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
          <h2 class="m-0 text-[15px] font-semibold">{{ t('auth.twoFactor') }}</h2>
          <StatusTag
            v-if="me"
            :value="me.totp_enabled ? 'active' : 'disabled'"
            :label="me.totp_enabled ? t('auth.totpEnabled') : t('auth.totpDisabled')"
          />
        </div>

        <NAlert v-if="recovery" type="warning" :title="t('auth.recoveryCodes')" class="mb-4">
          <p class="m-0 mb-3 text-[13px]">{{ t('auth.recoveryCodesHint') }}</p>
          <div class="mono grid grid-cols-2 gap-x-6 gap-y-1 text-[13px] sm:grid-cols-5">
            <span v-for="c in recovery" :key="c" class="select-all">{{ c }}</span>
          </div>
          <NButton size="small" class="mt-3" @click="downloadRecovery">
            <template #icon><Download :size="14" /></template>
            {{ t('auth.recoveryDownload') }}
          </NButton>
        </NAlert>

        <template v-if="me && !me.totp_enabled">
          <div v-if="!totpSetup">
            <NButton type="primary" :loading="totpBusy" @click="startTotp">
              <template #icon><ShieldCheck :size="15" /></template>
              {{ t('auth.totpSetup') }}
            </NButton>
          </div>
          <div v-else class="flex flex-col gap-5 md:flex-row">
            <div class="flex-none rounded-lg border border-line bg-white p-3 self-start">
              <NQrCode :value="totpSetup.otpauth_url" :size="176" :padding="0" color="#1b1a17" background-color="#ffffff" />
            </div>
            <div class="flex min-w-0 flex-1 flex-col gap-3">
              <div>
                <div class="mb-1 text-[12.5px] text-ink-3">{{ t('auth.totpSecret') }}</div>
                <CopyText :text="totpSetup.secret" />
              </div>
              <NForm label-placement="top" inline @submit.prevent="enableTotp">
                <NFormItem :label="t('auth.totpCode')">
                  <NInput
                    v-model:value="totpCode"
                    class="mono"
                    :maxlength="6"
                    placeholder="000000"
                    style="width: 160px"
                    :input-props="{ inputmode: 'numeric', autocomplete: 'one-time-code' }"
                  />
                </NFormItem>
                <NFormItem label=" ">
                  <NButton type="primary" attr-type="submit" :loading="totpBusy" :disabled="totpCode.trim().length < 6">
                    {{ t('auth.totpVerify') }}
                  </NButton>
                </NFormItem>
              </NForm>
            </div>
          </div>
        </template>
        <template v-else-if="me">
          <NForm label-placement="top" inline @submit.prevent="disableTotp">
            <NFormItem :label="t('auth.password')">
              <NInput
                v-model:value="disableForm.password"
                type="password"
                show-password-on="click"
                style="width: 220px"
                :input-props="{ autocomplete: 'current-password' }"
              />
            </NFormItem>
            <NFormItem :label="t('auth.totpCode')">
              <NInput
                v-model:value="disableForm.code"
                class="mono"
                :maxlength="6"
                style="width: 140px"
                :input-props="{ inputmode: 'numeric' }"
              />
            </NFormItem>
            <NFormItem label=" ">
              <NButton
                type="error"
                secondary
                attr-type="submit"
                :loading="totpBusy"
                :disabled="!disableForm.password || disableForm.code.trim().length !== 6"
              >
                {{ t('auth.totpDisable') }}
              </NButton>
            </NFormItem>
          </NForm>
        </template>
      </section>

      <section id="telegram" class="m-panel p-5 xl:col-span-2">
        <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
          <h2 class="m-0 text-[15px] font-semibold">{{ t('adm.tgTitle') }}</h2>
          <StatusTag
            v-if="me"
            :value="me.telegram_id ? 'active' : 'disabled'"
            :label="me.telegram_id ? `ID: ${me.telegram_id}` : t('usr.telegramUnbound')"
          />
        </div>
        <p class="m-0 mb-3 text-[12.5px] text-ink-3">{{ t('adm.tgHint') }}</p>
        <div class="flex flex-wrap items-center gap-2">
          <NButton type="primary" size="small" :loading="tgBusy" @click="generateTelegramBind">
            <template #icon><Send :size="14" /></template>
            {{ tgCode ? t('usr.tg.regenerate') : me?.telegram_id ? t('adm.tgRebind') : t('usr.tg.bind') }}
          </NButton>
          <NButton size="small" secondary :loading="tgRefreshing" @click="refreshTelegramStatus">
            <template #icon><RefreshCw :size="14" /></template>
            {{ t('common.refresh') }}
          </NButton>
        </div>
        <div v-if="tgCode" class="mt-3 flex flex-col gap-1.5 rounded-md border border-line bg-surface-2 px-3 py-2.5 text-[12.5px]">
          <div class="text-ink-2">{{ tgCode.link ? t('adm.tgHowTo') : t('adm.tgHowToCommand') }}</div>
          <div v-if="tgCode.link" class="flex min-w-0 items-center gap-2">
            <a :href="tgCode.link" target="_blank" rel="noopener" class="m-link inline-flex min-w-0 items-center gap-1">
              <ExternalLink :size="12" class="flex-none" /><span class="truncate">{{ tgCode.link }}</span>
            </a>
            <CopyText :text="tgCode.link" icon-only />
          </div>
          <div class="flex items-center gap-2">
            <span v-if="tgCode.link" class="text-ink-3">{{ t('adm.tgOrSend') }}</span>
            <CopyText :text="tgCode.command" />
          </div>
          <div class="text-ink-3">
            <i18n-t keypath="usr.tg.expires" scope="global">
              <template #time><TimeText :value="tgCode.expires_at" /></template>
            </i18n-t>
          </div>
        </div>
      </section>

      <section id="sessions" class="m-panel overflow-hidden xl:col-span-2">
        <div class="flex items-center justify-between border-b border-line px-5 pb-3 pt-5">
          <div>
            <h2 class="m-0 text-[15px] font-semibold">{{ t('auth.sessions') }}</h2>
          </div>
          <NButton size="small" secondary :loading="sessions.loading.value" @click="sessions.run">
            <template #icon><RefreshCw :size="14" /></template>
            {{ t('common.refresh') }}
          </NButton>
        </div>
        <AsyncState
          :loading="sessions.loading.value && !sessions.data.value"
          :error="sessions.error.value"
          :empty="!!sessions.data.value && !sessions.data.value.length"
          path="/api/v1/admin/auth/sessions"
          compact
          @retry="sessions.run"
        >
          <NDataTable
            size="small"
            :bordered="false"
            :class="{ 'm-no-thead': isMobile }"
            :columns="isMobile ? stackColumns(sessionColumns) : sessionColumns"
            :data="sessions.data.value ?? []"
            :row-key="(s: AdminSession) => s.id"
            :scroll-x="isMobile ? undefined : 760"
            table-layout="fixed"
          />
        </AsyncState>
      </section>
    </div>
  </div>
</template>
