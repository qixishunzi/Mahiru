<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NForm, NFormItem, NInput, NTag } from 'naive-ui'
import { adminApi } from '@/api'
import { useAuthStore } from '@/stores/auth'
import AsyncState from '@/components/common/AsyncState.vue'
import FieldLabel from '@/components/common/FieldLabel.vue'
import { confirmDialog, feedback, reportError } from '@/services/feedback'

// 验证: Cloudflare Turnstile on the login pages. On only with both keys; the
// secret is stored encrypted and never shown again.
interface CaptchaView {
  site_key: string
  secret_set: boolean
  enabled: boolean
  disabled_by_env: boolean
}
const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('settings:write'))
const view = ref<CaptchaView | null>(null)
const siteKey = ref('')
const secretKey = ref('')
const loading = ref(true)
const error = shallowRef<unknown>(null)
const saving = ref(false)

async function load() {
  loading.value = true
  error.value = null
  try {
    view.value = await adminApi.get<CaptchaView>('/settings/captcha')
    siteKey.value = view.value.site_key
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())

async function save(clear = false) {
  if (clear && !(await confirmDialog({ content: t('captcha.clearConfirm') }))) return
  saving.value = true
  try {
    view.value = await adminApi.put<CaptchaView>('/settings/captcha', clear ? { clear: true } : { site_key: siteKey.value.trim(), secret_key: secretKey.value.trim() })
    siteKey.value = view.value.site_key
    secretKey.value = ''
    feedback.success(t('sett.saved'))
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="m-panel max-w-[720px] p-5">
    <AsyncState :loading="loading" :error="error" path="/api/v1/admin/settings/captcha" compact @retry="load">
      <div class="flex flex-col gap-1">
        <div class="mb-2 flex items-center gap-2">
          <h3 class="m-0 text-[14px] font-semibold"><FieldLabel :text="t('captcha.title')" :help="t('captcha.lockout')" /></h3>
          <NTag v-if="view" size="small" :bordered="false" :type="view.enabled ? 'success' : 'default'">
            {{ view.enabled ? t('captcha.on') : t('captcha.off') }}
          </NTag>
        </div>
        <NAlert v-if="view?.disabled_by_env" type="warning" :show-icon="false" class="mb-3">{{ t('captcha.disabledByEnv') }}</NAlert>
        <NForm label-placement="top" @submit.prevent="save()">
          <NFormItem label="Site Key">
            <NInput v-model:value="siteKey" class="mono" :disabled="!canWrite" placeholder="0x4AAAAAAA…" />
          </NFormItem>
          <NFormItem label="Secret Key">
            <NInput
              v-model:value="secretKey"
              type="password"
              show-password-on="click"
              class="mono"
              :disabled="!canWrite"
              :placeholder="view?.secret_set ? t('captcha.secretSet') : '0x4AAAAAAA…'"
              :input-props="{ autocomplete: 'off' }"
            />
          </NFormItem>
          <div v-if="canWrite" class="flex justify-end gap-2">
            <NButton v-if="view?.site_key" quaternary :loading="saving" @click="save(true)">{{ t('captcha.clear') }}</NButton>
            <NButton
              type="primary"
              attr-type="submit"
              :loading="saving"
              :disabled="!siteKey.trim() || (!secretKey.trim() && !view?.secret_set)"
            >
              {{ t('common.save') }}
            </NButton>
          </div>
        </NForm>
      </div>
    </AsyncState>
  </div>
</template>
