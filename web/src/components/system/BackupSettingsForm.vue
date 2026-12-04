<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCheckbox, NCheckboxGroup, NForm, NFormItem, NInput, NInputNumber, NSwitch } from 'naive-ui'
import type { BackupSettings } from '@/api/types'
import { MASKED, secretForSave, systemApi } from '@/api/system'
import { isApiError } from '@/api/client'
import { useAsync } from '@/composables/useAsync'
import { useAuthStore } from '@/stores/auth'
import { feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import AsyncState from '@/components/common/AsyncState.vue'
import {
  BACKUP_GROUPS,
  BACKUP_GROUP_NAMES,
  BACKUP_MONO_KEYS,
  BACKUP_SECRET_KEYS,
  isBackupGroup,
  type BackupGroup,
} from '@/components/system/backupTargets'

// GET/PUT /settings/backup. Secret values (passphrase, keys, passwords,
// tokens) are never shown; an empty box keeps the stored value.

const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('settings:write'))

type Group = BackupGroup
const GROUPS = BACKUP_GROUPS
const GROUP_NAMES = BACKUP_GROUP_NAMES
const SECRET_KEYS = BACKUP_SECRET_KEYS
const MONO_KEYS = BACKUP_MONO_KEYS
const TARGETS = ['s3', 'r2', 'webdav', 'gdrive', 'telegram'] as const

interface FormState {
  schedule: string
  keep: number
  encrypt: boolean
  passphrase: string
  targets: string[]
  groups: Record<Group, Record<string, string>>
}

const state = useAsync((signal) => systemApi.backupSettings(signal))
const form = ref<FormState | null>(null)
const errors = ref<Record<string, string>>({})
const saving = ref(false)

const isGroup = isBackupGroup
const chosenGroups = computed(() => (form.value?.targets ?? []).filter(isGroup))

function fromApi(v: BackupSettings): FormState {
  const groups = {} as Record<Group, Record<string, string>>
  for (const g of GROUP_NAMES) {
    const src = v[g] ?? null
    const out: Record<string, string> = {}
    for (const k of GROUPS[g].keys) {
      const raw = src?.[k] ?? ''
      out[k] = SECRET_KEYS.has(k) && raw === MASKED ? '' : raw
    }
    groups[g] = out
  }
  return {
    schedule: v.schedule ?? '',
    keep: v.keep ?? 0,
    encrypt: !!v.encrypt,
    passphrase: v.passphrase === MASKED ? '' : (v.passphrase ?? ''),
    targets: v.targets?.length ? [...v.targets] : v.storage && v.storage !== 'local' ? [v.storage] : [],
    groups,
  }
}

watch(
  () => state.data.value,
  (v) => {
    if (v) form.value = fromApi(v)
  },
  { immediate: true },
)

function storedSecret(g: Group | null, key: string): string {
  const v = state.data.value
  if (!v) return ''
  if (!g) return v.passphrase ?? ''
  return v[g]?.[key] ?? ''
}

function toApi(f: FormState): BackupSettings {
  const out: BackupSettings = {
    schedule: f.schedule.trim(),
    keep: f.keep,
    encrypt: f.encrypt,
    passphrase: f.encrypt ? secretForSave(f.passphrase, storedSecret(null, 'passphrase')) : '',
    storage: f.targets[0] ?? 'local',
    targets: TARGETS.filter((x) => f.targets.includes(x)),
    s3: null,
    r2: null,
    webdav: null,
    gdrive: null,
  }
  for (const g of GROUP_NAMES) {
    if (!f.targets.includes(g)) {
      out[g] = state.data.value?.[g] ?? null
      continue
    }
    const m: Record<string, string> = {}
    for (const k of GROUPS[g].keys) {
      const v = f.groups[g][k] ?? ''
      m[k] = SECRET_KEYS.has(k) ? secretForSave(v, storedSecret(g, k)) : v.trim()
    }
    out[g] = m
  }
  return out
}

function validate(f: FormState): boolean {
  const e: Record<string, string> = {}
  if (f.encrypt && !f.passphrase && !storedSecret(null, 'passphrase')) e.passphrase = t('common.required')
  for (const g of f.targets.filter(isGroup)) {
    for (const k of GROUPS[g].required) {
      const v = f.groups[g][k]?.trim()
      if (!v && !(SECRET_KEYS.has(k) && storedSecret(g, k))) e[`${g}.${k}`] = t('common.required')
    }
  }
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
    else
      for (const x of (r.results ?? []).filter((x) => !x.ok)) {
        feedback.error(t('sett.backupTestFailed', { step: `${enumLabel(x.target)} ${x.step ?? ''}`.trim(), error: x.error ?? '' }))
      }
  } catch (err) {
    reportError(err)
  } finally {
    testing.value = false
  }
}

const secretPlaceholder = (g: Group | null, key: string) =>
  storedSecret(g, key) ? t('common.unchangedSecret') : t('common.inputPlaceholder')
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
      <NFormItem :label="t('bak.targets')">
        <NCheckboxGroup v-model:value="form.targets">
          <div class="flex flex-wrap gap-x-5 gap-y-2">
            <NCheckbox v-for="x in TARGETS" :key="x" :value="x" :label="enumLabel(x)" />
          </div>
        </NCheckboxGroup>
      </NFormItem>

      <section v-for="group in chosenGroups" :key="group" class="mb-3 rounded-md border border-line p-4">
        <div class="m-eyebrow mb-3">{{ GROUPS[group].title }}</div>
        <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
          <NFormItem
            v-for="k in GROUPS[group].keys"
            :key="`${group}.${k}`"
            :label="t(`bak.${group}.${k}`)"
            :required="GROUPS[group].required.includes(k)"
            :validation-status="errors[`${group}.${k}`] ? 'error' : undefined"
            :feedback="errors[`${group}.${k}`]"
          >
            <NInput
              v-if="SECRET_KEYS.has(k)"
              v-model:value="form.groups[group][k]"
              type="password"
              show-password-on="click"
              :placeholder="secretPlaceholder(group, k)"
              :input-props="{ autocomplete: 'new-password' }"
            />
            <NInput v-else v-model:value="form.groups[group][k]" :class="MONO_KEYS.has(k) ? 'mono' : ''" />
          </NFormItem>
        </div>
      </section>
      <div v-if="form.targets.includes('telegram')" class="mb-4 text-[12.5px] text-ink-3">{{ t('bak.telegramHint') }}</div>

      <div v-if="canWrite" class="flex justify-end gap-2">
        <NButton v-if="form.targets.length" :loading="testing" @click="testTarget">{{ t('sett.backupTest') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('common.save') }}</NButton>
      </div>
      <div v-else class="text-[12.5px] text-ink-3">{{ t('sett.readOnlyHint') }}</div>
    </NForm>
  </AsyncState>
</template>
