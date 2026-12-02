<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NModal } from 'naive-ui'
import type { Certificate } from '@/api/types'
import { configApi } from '@/api/config'
import { isApiError } from '@/api/client'
import { feedback, reportError } from '@/services/feedback'
import { looksLikeCertificate, looksLikePrivateKey } from './configHelpers'
import PemField from './PemField.vue'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; done: [Certificate] }>()
const { t } = useI18n()

const name = ref('')
const certPem = ref('')
const keyPem = ref('')
const errors = ref<Record<string, string>>({})
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (s) {
      name.value = ''
      certPem.value = ''
      keyPem.value = ''
      errors.value = {}
    }
  },
)

async function submit() {
  const e: Record<string, string> = {}
  if (!name.value.trim()) e.name = t('common.required')
  if (!looksLikeCertificate(certPem.value)) e.cert_pem = t('cert.certInvalid')
  if (!looksLikePrivateKey(keyPem.value)) e.key_pem = t('cert.keyInvalid')
  errors.value = e
  if (Object.keys(e).length) return
  saving.value = true
  try {
    const c = await configApi.importCertificate({ name: name.value.trim(), cert_pem: certPem.value.trim(), key_pem: keyPem.value.trim() })
    // clear the private key from memory as soon as it was submitted
    keyPem.value = ''
    feedback.success(t('cert.imported'))
    emit('done', c)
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
    :title="t('cert.importTitle')"
    :mask-closable="!saving"
    style="width: min(640px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('fields.name')" required :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
        <NInput v-model:value="name" :maxlength="128" />
      </NFormItem>
      <NFormItem required :validation-status="errors.cert_pem ? 'error' : undefined" :feedback="errors.cert_pem">
        <template #label><FieldLabel :text="t('cert.certPem')" :help="t('cert.chainHint')" /></template>
        <PemField v-model="certPem" placeholder="-----BEGIN CERTIFICATE-----" :status="errors.cert_pem ? 'error' : undefined" />
      </NFormItem>
      <NFormItem :label="t('cert.keyPem')" required :validation-status="errors.key_pem ? 'error' : undefined" :feedback="errors.key_pem">
        <PemField v-model="keyPem" placeholder="-----BEGIN PRIVATE KEY-----" :status="errors.key_pem ? 'error' : undefined" secret />
      </NFormItem>
      <div class="flex justify-end gap-2">
        <NButton :disabled="saving" @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('cert.import') }}</NButton>
      </div>
    </NForm>
  </NModal>
</template>
