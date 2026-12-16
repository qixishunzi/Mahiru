<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NCheckbox, NForm, NFormItem, NInput, NInputNumber, NModal, NRadioButton, NRadioGroup, NSelect, NSwitch } from 'naive-ui'
import type { Certificate } from '@/api/types'
import { configApi } from '@/api/config'
import { isApiError } from '@/api/client'
import { feedback, reportError } from '@/services/feedback'
import RefSelect from '@/components/resource/RefSelect.vue'
import TagsInput from '@/components/resource/TagsInput.vue'

// ACME request: POST /certificates/acme creates the record and starts
// issuing it; the CA's terms must be accepted.

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; done: [Certificate] }>()
const { t } = useI18n()

// CA directory endpoints are configuration values sent to the panel; the
// browser never contacts them.
const CA_PRESETS = [
  { key: 'letsencrypt', url: 'https://acme-v02.api.letsencrypt.org/directory' },
  { key: 'letsencryptStaging', url: 'https://acme-staging-v02.api.letsencrypt.org/directory' },
]

const name = ref('')
const domains = ref<string[]>([])
const challenge = ref<'http-01' | 'dns-01'>('dns-01')
const dnsProvider = ref<string | null>(null)
const email = ref('')
const caKey = ref<string>('letsencrypt')
const caCustom = ref('')
const autoRenew = ref(true)
const renewBefore = ref(30)
const agree = ref(false)
const errors = ref<Record<string, string>>({})
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    name.value = ''
    domains.value = []
    challenge.value = 'dns-01'
    dnsProvider.value = null
    email.value = ''
    caKey.value = 'letsencrypt'
    caCustom.value = ''
    autoRenew.value = true
    renewBefore.value = 30
    agree.value = false
    errors.value = {}
  },
)

const hasWildcard = computed(() => domains.value.some((d) => d.startsWith('*.')))
watch(hasWildcard, (w) => {
  if (w && challenge.value === 'http-01') challenge.value = 'dns-01'
})
const caUrl = computed(() =>
  caKey.value === 'custom' ? caCustom.value.trim() : (CA_PRESETS.find((p) => p.key === caKey.value)?.url ?? ''),
)
const caOptions = computed(() => [
  ...CA_PRESETS.map((p) => ({ label: t(`cert.ca.${p.key}`), value: p.key })),
  { label: t('cert.ca.custom'), value: 'custom' },
])

// Template attributes must not contain double slashes (vue-tsc codegen issue).
const HTTPS_PREFIX = 'https://'
const DOMAIN = /^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/i

async function submit() {
  const e: Record<string, string> = {}
  if (!name.value.trim()) e.name = t('common.required')
  if (!domains.value.length) e.domains = t('common.required')
  const bad = domains.value.find((d) => !DOMAIN.test(d))
  if (bad) e.domains = t('cert.badDomain', { v: bad })
  if (hasWildcard.value && challenge.value !== 'dns-01') e.challenge_type = t('cert.wildcardNeedsDns')
  if (challenge.value === 'dns-01' && !dnsProvider.value) e.dns_provider_id = t('common.required')
  if (!caUrl.value || !/^https:\/\//.test(caUrl.value)) e.ca_url = t('cert.caInvalid')
  if (!agree.value) e.agree_tos = t('cert.agreeRequired')
  errors.value = e
  if (Object.keys(e).length) return
  saving.value = true
  let created: Certificate
  try {
    created = await configApi.requestAcmeCertificate({
      name: name.value.trim(),
      domains: domains.value,
      challenge_type: challenge.value === 'dns-01' ? 'dns01' : 'http01',
      dns_provider_id: challenge.value === 'dns-01' ? (dnsProvider.value ?? undefined) : undefined,
      acme_email: email.value.trim() || undefined,
      ca_url: caUrl.value,
      agree_tos: agree.value,
      auto_renew: autoRenew.value,
      renew_before_days: renewBefore.value,
    })
    feedback.success(t('cert.requested'))
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
    return
  } finally {
    saving.value = false
  }
  emit('done', created)
  emit('update:show', false)
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('cert.requestTitle')"
    :mask-closable="!saving"
    style="width: min(600px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('fields.name')" required :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
        <NInput v-model:value="name" :maxlength="128" />
      </NFormItem>
      <NFormItem required :validation-status="errors.domains ? 'error' : undefined" :feedback="errors.domains">
        <template #label><FieldLabel :text="t('fields.domains')" :help="t('cert.domainsHint')" /></template>
        <TagsInput v-model="domains" />
      </NFormItem>
      <NFormItem :validation-status="errors.challenge_type ? 'error' : undefined" :feedback="errors.challenge_type">
        <template #label><FieldLabel :text="t('fields.challenge_type')" :help="t('cert.challengeHint')" /></template>
        <NRadioGroup v-model:value="challenge" size="small">
          <NRadioButton value="dns-01">DNS-01</NRadioButton>
          <NRadioButton value="http-01" :disabled="hasWildcard">HTTP-01</NRadioButton>
        </NRadioGroup>
      </NFormItem>
      <NFormItem
        v-if="challenge === 'dns-01'"
        :label="t('fields.dns_provider_id')"
        required
        :validation-status="errors.dns_provider_id ? 'error' : undefined"
        :feedback="errors.dns_provider_id"
      >
        <RefSelect v-model="dnsProvider" resource="dns-providers" />
      </NFormItem>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :feedback="errors.acme_email" :validation-status="errors.acme_email ? 'error' : undefined">
          <template #label><FieldLabel :text="t('fields.acme_email')" :help="t('cert.emailHint')" /></template>
          <NInput v-model:value="email" :input-props="{ type: 'email', autocomplete: 'email' }" />
        </NFormItem>
        <NFormItem :label="t('cert.caLabel')" :validation-status="errors.ca_url ? 'error' : undefined" :feedback="errors.ca_url">
          <NSelect v-model:value="caKey" :options="caOptions" />
        </NFormItem>
      </div>
      <NFormItem
        v-if="caKey === 'custom'"
        :label="t('fields.ca_url')"
        :validation-status="errors.ca_url ? 'error' : undefined"
        :feedback="errors.ca_url"
      >
        <NInput v-model:value="caCustom" class="mono" :placeholder="HTTPS_PREFIX" />
      </NFormItem>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :label="t('fields.auto_renew')">
          <NSwitch v-model:value="autoRenew" />
        </NFormItem>
        <NFormItem :label="t('fields.renew_before_days')">
          <NInputNumber
            :value="renewBefore"
            :min="1"
            :max="60"
            :precision="0"
            class="w-full"
            :disabled="!autoRenew"
            @update:value="(v: number | null) => (renewBefore = v ?? 30)"
          />
        </NFormItem>
      </div>
      <NAlert v-if="challenge === 'http-01'" type="info" :show-icon="false" class="mb-4 text-[12.5px]">
        {{ t('cert.http01Hint') }}
      </NAlert>
      <NFormItem :show-label="false" :validation-status="errors.agree_tos ? 'error' : undefined" :feedback="errors.agree_tos">
        <NCheckbox v-model:checked="agree">{{ t('cert.agreeTos') }}</NCheckbox>
      </NFormItem>
      <div class="flex justify-end gap-2">
        <NButton :disabled="saving" @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('cert.request') }}</NButton>
      </div>
    </NForm>
  </NModal>
</template>
