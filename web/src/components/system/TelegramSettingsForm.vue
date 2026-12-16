<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NSwitch, NTimePicker } from 'naive-ui'
import type { SiteSettings, TelegramNotify, TelegramSettings } from '@/api/types'
import { MASKED, secretForSave, systemApi } from '@/api/system'
import { isApiError } from '@/api/client'
import { useAsync } from '@/composables/useAsync'
import { useAuthStore } from '@/stores/auth'
import { useSystemStore } from '@/stores/system'
import { feedback, reportError } from '@/services/feedback'
import AsyncState from '@/components/common/AsyncState.vue'

// GET/PUT /settings/telegram. The bot token is a secret: an empty box keeps
// the stored token. The bot answers accounts bound in the panel only (user
// dialog → Telegram → 绑定, or the user center); 通知推送 goes to bound
// administrators, so no separate notification channel is needed.

const { t } = useI18n()
const auth = useAuthStore()
const system = useSystemStore()
const canWrite = computed(() => auth.can('settings:write'))

interface FormState {
  enabled: boolean
  bot_token: string
  telegram_mini_app: boolean
  notify: TelegramNotify
}

const state = useAsync((signal) => systemApi.telegram(signal))
const siteState = useAsync((signal) => systemApi.site(signal))
const form = ref<FormState | null>(null)
const baseForm = ref<FormState | null>(null)
const miniAppTouched = ref(false)
const errors = ref<Record<string, string>>({})
const saving = ref(false)

const NOTIFY_KEYS = ['alerts', 'server_status', 'login', 'subscription', 'daily'] as const

function buildNotify(v: TelegramSettings): TelegramNotify {
  return {
    alerts: v.notify?.alerts ?? true,
    server_status: v.notify?.server_status ?? true,
    login: !!v.notify?.login,
    subscription: !!v.notify?.subscription,
    daily: !!v.notify?.daily,
    daily_at: v.notify?.daily_at || '20:00',
  }
}

watch(
  () => state.data.value,
  (v) => {
    if (!v) return
    const miniApp = siteState.data.value ? !!siteState.data.value.telegram_mini_app : (form.value?.telegram_mini_app ?? false)
    const snap: FormState = {
      enabled: !!v.enabled,
      bot_token: v.bot_token === MASKED ? '' : (v.bot_token ?? ''),
      telegram_mini_app: miniApp,
      notify: buildNotify(v),
    }
    form.value = { ...snap, notify: { ...snap.notify } }
    baseForm.value = { ...snap, notify: { ...snap.notify } }
    miniAppTouched.value = false
  },
  { immediate: true },
)

watch(
  () => siteState.data.value,
  (site) => {
    if (!site) return
    const miniApp = !!site.telegram_mini_app
    if (baseForm.value) baseForm.value = { ...baseForm.value, telegram_mini_app: miniApp }
    if (form.value && !miniAppTouched.value) form.value.telegram_mini_app = miniApp
  },
  { immediate: true },
)

const isDirty = computed(() => !!form.value && !!baseForm.value && JSON.stringify(form.value) !== JSON.stringify(baseForm.value))
defineExpose({ isDirty })

const tokenStored = computed(() => !!state.data.value?.bot_token)
const botName = computed(() => state.data.value?.bot_name || '')

async function save() {
  const f = form.value
  if (!f) return
  const e: Record<string, string> = {}
  if (f.enabled && !f.bot_token && !tokenStored.value) e.bot_token = t('common.required')
  errors.value = e
  if (Object.keys(e).length) return
  const body: TelegramSettings = {
    enabled: f.enabled,
    bot_token: secretForSave(f.bot_token, state.data.value?.bot_token),
    bot_name: botName.value,
    notify: { ...f.notify },
  }
  saving.value = true
  try {
    await systemApi.saveTelegram(body)
    if (siteState.data.value && siteState.data.value.telegram_mini_app !== f.telegram_mini_app) {
      const updatedSite: SiteSettings = { ...siteState.data.value, telegram_mini_app: f.telegram_mini_app }
      siteState.data.value = await systemApi.saveSite(updatedSite)
      await system.load(true).catch(() => null)
    }
    feedback.success(t('sett.saved'))
    await state.run()
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AsyncState :loading="state.loading.value && !form" :error="state.error.value" path="/api/v1/admin/settings/telegram" @retry="state.run">
    <NForm v-if="form" label-placement="top" :disabled="!canWrite" class="flex max-w-3xl flex-col gap-4" @submit.prevent="save">
      <section class="m-panel p-5">
        <NFormItem>
          <template #label><FieldLabel :text="t('common.enable')" :help="t('sett.telegramEnabledHint')" /></template>
          <NSwitch v-model:value="form.enabled" />
        </NFormItem>
        <NFormItem>
          <template #label><FieldLabel :text="t('fields.telegram_mini_app')" :help="t('sett.miniAppHint')" /></template>
          <NSwitch
            :value="form.telegram_mini_app"
            @update:value="(v: boolean) => { if (form) { form.telegram_mini_app = v; miniAppTouched = true } }"
          />
        </NFormItem>
        <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
          <NFormItem :validation-status="errors.bot_token ? 'error' : undefined" :feedback="errors.bot_token">
            <template #label><FieldLabel :text="t('fields.bot_token')" :help="t('sett.botTokenHint')" /></template>
            <NInput
              v-model:value="form.bot_token"
              type="password"
              show-password-on="click"
              class="mono"
              :placeholder="tokenStored ? t('common.unchangedSecret') : '123456:ABC…'"
              :input-props="{ autocomplete: 'off' }"
            />
          </NFormItem>
          <NFormItem>
            <template #label><FieldLabel :text="t('fields.bot_name')" :help="t('sett.botNameAuto')" /></template>
            <div class="mono text-[13px]" :class="botName ? 'text-ink' : 'text-ink-3'">{{ botName ? '@' + botName : t('sett.botNamePending') }}</div>
          </NFormItem>
        </div>
        <div class="rounded-md bg-surface-2 px-3 py-2.5 text-[12.5px] leading-relaxed text-ink-2">{{ t('sett.telegramBindHow') }}</div>
      </section>

      <section class="m-panel p-5">
        <h3 class="m-0 mb-1 text-[14px] font-semibold">{{ t('sett.tgNotify.title') }}</h3>
        <div class="mb-3 text-[12.5px] text-ink-3">{{ t('sett.tgNotify.hint') }}</div>
        <ul class="m-0 flex list-none flex-col divide-y divide-line p-0">
          <li v-for="k in NOTIFY_KEYS" :key="k" class="flex items-center justify-between gap-3 py-2.5">
            <div class="min-w-0">
              <div class="text-[13.5px]">{{ t(`sett.tgNotify.${k}`) }}</div>
              <div class="text-[12px] text-ink-3">{{ t(`sett.tgNotify.${k}Hint`) }}</div>
            </div>
            <div class="flex flex-none items-center gap-2">
              <NTimePicker
                v-if="k === 'daily' && form.notify.daily"
                size="small"
                class="w-[96px]"
                format="HH:mm"
                value-format="HH:mm"
                :formatted-value="form.notify.daily_at"
                :disabled="!canWrite"
                @update:formatted-value="(v: string | null) => form && (form.notify.daily_at = v || '20:00')"
              />
              <NSwitch v-model:value="form.notify[k]" />
            </div>
          </li>
        </ul>
      </section>

      <div v-if="canWrite" class="flex justify-end">
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('common.save') }}</NButton>
      </div>
      <div v-else class="text-[12.5px] text-ink-3">{{ t('sett.readOnlyHint') }}</div>
    </NForm>
  </AsyncState>
</template>
