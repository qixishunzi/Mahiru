<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import type { BackupSettings } from '@/api/types'
import { MASKED, secretForSave, systemApi } from '@/api/system'
import { isApiError } from '@/api/client'
import { useAsync } from '@/composables/useAsync'
import { useAuthStore } from '@/stores/auth'
import { feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import AsyncState from '@/components/common/AsyncState.vue'

// GET/PUT /settings/backup. Secret values (passphrase, S3 secret key, WebDAV
// password) are never shown; an empty box keeps the stored value.

const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('settings:write'))

const S3_KEYS = ['endpoint', 'bucket', 'region', 'access_key', 'secret_key', 'prefix'] as const
const WEBDAV_KEYS = ['url', 'username', 'password'] as const
const SECRET_KEYS = new Set(['secret_key', 'password'])

interface FormState {
  schedule: string
  keep: number
  encrypt: boolean
  passphrase: string
  storage: string
  s3: Record<string, string>
  webdav: Record<string, string>
}

const state = useAsync((signal) => systemApi.backupSettings(signal))
const form = ref<FormState | null>(null)
const errors = ref<Record<string, string>>({})
const saving = ref(false)

function fromApi(v: BackupSettings): FormState {
  const map = (src: Record<string, string> | null, keys: readonly string[]) => {
    const out: Record<string, string> = {}
    for (const k of keys) {
      const raw = src?.[k] ?? ''
      out[k] = SECRET_KEYS.has(k) && raw === MASKED ? '' : raw
    }
    return out
  }
  return {
    schedule: v.schedule ?? '',
    keep: v.keep ?? 0,
    encrypt: !!v.encrypt,
    passphrase: v.passphrase === MASKED ? '' : (v.passphrase ?? ''),
    storage: v.storage || 'local',
    s3: map(v.s3, S3_KEYS),
    webdav: map(v.webdav, WEBDAV_KEYS),
  }
}

watch(
  () => state.data.value,
  (v) => {
    if (v) form.value = fromApi(v)
  },
  { immediate: true },
)

function storedSecret(group: 's3' | 'webdav' | null, key: string): string {
  const v = state.data.value
  if (!v) return ''
  if (!group) return v.passphrase ?? ''
  return v[group]?.[key] ?? ''
}

function toApi(f: FormState): BackupSettings {
  const map = (group: 's3' | 'webdav', keys: readonly string[]) => {
    const out: Record<string, string> = {}
    for (const k of keys) {
      const v = f[group][k] ?? ''
      out[k] = SECRET_KEYS.has(k) ? secretForSave(v, storedSecret(group, k)) : v.trim()
    }
    return out
  }
  return {
    schedule: f.schedule.trim(),
    keep: f.keep,
    encrypt: f.encrypt,
    passphrase: f.encrypt ? secretForSave(f.passphrase, storedSecret(null, 'passphrase')) : '',
    storage: f.storage,
    s3: f.storage === 's3' ? map('s3', S3_KEYS) : (state.data.value?.s3 ?? null),
    webdav: f.storage === 'webdav' ? map('webdav', WEBDAV_KEYS) : (state.data.value?.webdav ?? null),
  }
}

function validate(f: FormState): boolean {
  const e: Record<string, string> = {}
  if (f.encrypt && !f.passphrase && !storedSecret(null, 'passphrase')) e.passphrase = t('common.required')
  if (f.storage === 's3') {
    for (const k of ['endpoint', 'bucket', 'access_key'] as const) if (!f.s3[k]?.trim()) e[`s3.${k}`] = t('common.required')
    if (!f.s3.secret_key && !storedSecret('s3', 'secret_key')) e['s3.secret_key'] = t('common.required')
  }
  if (f.storage === 'webdav' && !f.webdav.url?.trim()) e['webdav.url'] = t('common.required')
  errors.value = e
  return !Object.keys(e).length
}

async function save() {
  const f = form.value
  if (!f || !validate(f)) return
  saving.value = true
  try {
    await systemApi.saveBackupSettings(toApi(f))
    feedback.success(t('sett.saved'))
    await state.run()
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
  } finally {
    saving.value = false
  }
}

const testing = ref(false)
async function testTarget() {
  const f = form.value
  if (!f || !validate(f)) return
  testing.value = true
  try {
    const r = await systemApi.testBackupTarget(toApi(f))
    if (r.ok) feedback.success(t('sett.backupTestOk'))
    else feedback.error(t('sett.backupTestFailed', { step: r.step ?? '', error: r.error ?? '' }))
  } catch (err) {
    reportError(err)
  } finally {
    testing.value = false
  }
}

const storageOptions = computed(() => ['local', 's3', 'webdav'].map((v) => ({ label: enumLabel(v), value: v })))
const secretPlaceholder = (group: 's3' | 'webdav' | null, key: string) =>
  storedSecret(group, key) ? t('common.unchangedSecret') : t('common.inputPlaceholder')
</script>

<template>
  <AsyncState :loading="state.loading.value && !form" :error="state.error.value" path="/api/v1/admin/settings/backup" @retry="state.run">
    <NForm v-if="form" label-placement="top" :disabled="!canWrite" class="max-w-3xl" @submit.prevent="save">
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem>
          <template #label><FieldLabel :text="t('bak.schedule')" :help="t('bak.scheduleHint')" /></template>
          <NInput v-model:value="form.schedule" class="mono" placeholder="@daily" />
        </NFormItem>
        <NFormItem>
          <template #label><FieldLabel :text="t('fields.keep')" :help="t('bak.keepHint')" /></template>
          <NInputNumber
            :value="form.keep"
            :min="0"
            :max="1000"
            :precision="0"
            class="w-full"
            @update:value="(v: number | null) => form && (form.keep = v ?? 0)"
          />
        </NFormItem>
      </div>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :label="t('fields.encrypt')">
          <NSwitch v-model:value="form.encrypt" />
        </NFormItem>
        <NFormItem v-if="form.encrypt" :validation-status="errors.passphrase ? 'error' : undefined" :feedback="errors.passphrase">
          <template #label><FieldLabel :text="t('fields.passphrase')" :help="t('bak.passphraseHint')" /></template>
          <NInput
            v-model:value="form.passphrase"
            type="password"
            show-password-on="click"
            :placeholder="secretPlaceholder(null, 'passphrase')"
            :input-props="{ autocomplete: 'new-password' }"
          />
        </NFormItem>
      </div>
      <NFormItem :label="t('fields.storage')">
        <NSelect v-model:value="form.storage" :options="storageOptions" style="max-width: 280px" />
      </NFormItem>

      <section v-if="form.storage === 's3'" class="mb-2 rounded-md border border-line p-4">
        <div class="m-eyebrow mb-3">S3</div>
        <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
          <NFormItem
            v-for="k in S3_KEYS"
            :key="k"
            :label="t(`bak.s3.${k}`)"
            :required="k === 'endpoint' || k === 'bucket' || k === 'access_key' || k === 'secret_key'"
            :validation-status="errors[`s3.${k}`] ? 'error' : undefined"
            :feedback="errors[`s3.${k}`]"
          >
            <NInput
              v-if="SECRET_KEYS.has(k)"
              v-model:value="form.s3[k]"
              type="password"
              show-password-on="click"
              :placeholder="secretPlaceholder('s3', k)"
              :input-props="{ autocomplete: 'new-password' }"
            />
            <NInput v-else v-model:value="form.s3[k]" :class="k === 'endpoint' ? 'mono' : ''" />
          </NFormItem>
        </div>
      </section>

      <section v-if="form.storage === 'webdav'" class="mb-2 rounded-md border border-line p-4">
        <div class="m-eyebrow mb-3">WebDAV</div>
        <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
          <NFormItem
            v-for="k in WEBDAV_KEYS"
            :key="k"
            :label="t(`bak.webdav.${k}`)"
            :required="k === 'url'"
            :validation-status="errors[`webdav.${k}`] ? 'error' : undefined"
            :feedback="errors[`webdav.${k}`]"
          >
            <NInput
              v-if="SECRET_KEYS.has(k)"
              v-model:value="form.webdav[k]"
              type="password"
              show-password-on="click"
              :placeholder="secretPlaceholder('webdav', k)"
              :input-props="{ autocomplete: 'new-password' }"
            />
            <NInput v-else v-model:value="form.webdav[k]" :class="k === 'url' ? 'mono' : ''" />
          </NFormItem>
        </div>
      </section>

      <div v-if="canWrite" class="flex justify-end gap-2">
        <NButton v-if="form.storage === 's3' || form.storage === 'webdav'" :loading="testing" @click="testTarget">{{ t('sett.backupTest') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('common.save') }}</NButton>
      </div>
      <div v-else class="text-[12.5px] text-ink-3">{{ t('sett.readOnlyHint') }}</div>
    </NForm>
  </AsyncState>
</template>
