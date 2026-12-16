<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDatePicker, NForm, NFormItem, NInput, NInputNumber, NModal, NRadioButton, NRadioGroup, NSwitch } from 'naive-ui'
import type { IssuedAPIToken, PermissionCatalog } from '@/api/types'
import { systemApi } from '@/api/system'
import { isApiError } from '@/api/client'
import { reportError } from '@/services/feedback'
import TagsInput from '@/components/resource/TagsInput.vue'
import PermissionMatrix from './PermissionMatrix.vue'

const props = defineProps<{ show: boolean; catalog?: PermissionCatalog | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [IssuedAPIToken] }>()
const { t } = useI18n()

type ExpiryPreset = '30' | '90' | '365' | 'never' | 'custom'

const name = ref('')
const scopes = ref<string[]>([])
const preset = ref<ExpiryPreset>('90')
const customExpiry = ref<number | null>(null)
const cidrs = ref<string[]>([])
const rate = ref<number>(0)
const mcp = ref(false)
const errors = ref<Record<string, string>>({})
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    name.value = ''
    scopes.value = []
    preset.value = '90'
    customExpiry.value = null
    cidrs.value = []
    rate.value = 0
    mcp.value = false
    errors.value = {}
  },
)

const expiresAt = computed<string | null>(() => {
  if (preset.value === 'never') return null
  if (preset.value === 'custom') return customExpiry.value ? new Date(customExpiry.value).toISOString() : null
  return new Date(Date.now() + Number(preset.value) * 86400000).toISOString()
})

async function submit() {
  const e: Record<string, string> = {}
  if (!name.value.trim()) e.name = t('common.required')
  if (!scopes.value.length) e.scopes = t('tok.noScopes')
  if (preset.value === 'custom' && (!customExpiry.value || customExpiry.value <= Date.now())) e.expires_at = t('tok.expiryFuture')
  errors.value = e
  if (Object.keys(e).length) return
  saving.value = true
  try {
    const issued = await systemApi.issueToken({
      name: name.value.trim(),
      scopes: scopes.value,
      expires_at: expiresAt.value,
      allowed_cidrs: cidrs.value,
      rate_per_min: rate.value,
      mcp: mcp.value,
    })
    emit('created', issued)
    emit('update:show', false)
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('tok.createTitle')"
    :mask-closable="!saving"
    style="width: min(720px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('fields.name')" required :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
        <NInput v-model:value="name" :maxlength="64" />
      </NFormItem>
      <NFormItem required :validation-status="errors.scopes ? 'error' : undefined" :feedback="errors.scopes">
        <template #label><FieldLabel :text="t('tok.scopes')" :help="t('tok.scopesHint')" /></template>
        <div v-if="catalog" class="max-h-[46vh] w-full overflow-y-auto pr-1">
          <PermissionMatrix v-model="scopes" :catalog="catalog" :allow-super="false" :allow-all="false" />
        </div>
        <TagsInput v-else v-model="scopes" />
      </NFormItem>
      <NFormItem :label="t('tok.expires')" :validation-status="errors.expires_at ? 'error' : undefined" :feedback="errors.expires_at">
        <div class="flex w-full flex-col gap-2">
          <NRadioGroup v-model:value="preset" size="small">
            <NRadioButton value="30">{{ t('tok.days30') }}</NRadioButton>
            <NRadioButton value="90">{{ t('tok.days90') }}</NRadioButton>
            <NRadioButton value="365">{{ t('tok.days365') }}</NRadioButton>
            <NRadioButton value="never">{{ t('tok.never') }}</NRadioButton>
            <NRadioButton value="custom">{{ t('tok.custom') }}</NRadioButton>
          </NRadioGroup>
          <NDatePicker
            v-if="preset === 'custom'"
            v-model:value="customExpiry"
            type="datetime"
            clearable
            :is-date-disabled="(ts: number) => ts < Date.now() - 86400000"
          />
        </div>
      </NFormItem>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :feedback="errors.allowed_cidrs" :validation-status="errors.allowed_cidrs ? 'error' : undefined">
          <template #label><FieldLabel :text="t('fields.allowed_cidrs')" :help="t('tok.cidrHint')" /></template>
          <TagsInput v-model="cidrs" cidr />
        </NFormItem>
        <NFormItem :feedback="errors.rate_per_min" :validation-status="errors.rate_per_min ? 'error' : undefined">
          <template #label><FieldLabel :text="t('fields.rate_per_min')" :help="t('tok.rateHint')" /></template>
          <NInputNumber
            :value="rate"
            :min="0"
            :max="100000"
            :precision="0"
            class="w-full"
            @update:value="(v: number | null) => (rate = v ?? 0)"
          />
        </NFormItem>
      </div>
      <NFormItem>
        <template #label><FieldLabel :text="t('fields.mcp')" :help="t('tok.mcpHint')" /></template>
        <NSwitch v-model:value="mcp" />
      </NFormItem>
      <div class="flex justify-end gap-2">
        <NButton :disabled="saving" @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('tok.create') }}</NButton>
      </div>
    </NForm>
  </NModal>
</template>
