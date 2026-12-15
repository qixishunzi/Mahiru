<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NTag } from 'naive-ui'
import { Download, KeyRound } from '@lucide/vue'
import type { Certificate } from '@/api/types'
import { configApi } from '@/api/config'
import { useAuthStore } from '@/stores/auth'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { reportError } from '@/services/feedback'
import { downloadText } from '@/utils/browser'
import { enumLabel } from '@/utils/labels'
import CodeBlock from '@/components/common/CodeBlock.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import ExpiryText from './ExpiryText.vue'
import AppDialog from '@/components/common/AppDialog.vue'

// Certificate details. The private key is fetched on demand only for
// administrators holding certificates:read_key and is dropped on close.

const props = defineProps<{ show: boolean; cert: Certificate | null }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()
const auth = useAuthStore()
const { isMobile } = useBreakpoint()

const keyPem = ref<string | null>(null)
const keyLoading = ref(false)

watch(
  () => [props.show, props.cert?.id] as const,
  () => {
    keyPem.value = null
  },
)

const canReadKey = computed(() => auth.can('certificates:read_key'))
const fileBase = computed(() => (props.cert?.name || props.cert?.id || 'certificate').replace(/[^\w.-]+/g, '_'))

async function loadKey() {
  if (!props.cert) return
  keyLoading.value = true
  try {
    keyPem.value = (await configApi.certificateKey(props.cert.id)).key_pem
  } catch (e) {
    reportError(e)
  } finally {
    keyLoading.value = false
  }
}
</script>

<template>
  <AppDialog :show="show" :width="isMobile ? '100%' : 620" :title="cert?.name ?? t('cert.details')" @update:show="emit('update:show', $event)">
      <template v-if="cert">
        <dl class="m-kv mb-5">
          <dt>{{ t('fields.status') }}</dt>
          <dd><StatusTag :value="cert.status" /></dd>
          <dt>{{ t('fields.domains') }}</dt>
          <dd class="flex flex-wrap gap-1">
            <NTag v-for="d in cert.domains ?? []" :key="d" size="small" :bordered="false" class="mono">{{ d }}</NTag>
            <span v-if="!(cert.domains ?? []).length" class="text-ink-3">—</span>
          </dd>
          <dt>{{ t('fields.source') }}</dt>
          <dd>{{ enumLabel(cert.source) || '—' }}</dd>
          <dt>{{ t('fields.issuer') }}</dt>
          <dd>{{ cert.issuer || '—' }}</dd>
          <dt>{{ t('fields.serial') }}</dt>
          <dd class="mono">{{ cert.serial || '—' }}</dd>
          <dt>{{ t('fields.not_before') }}</dt>
          <dd><TimeText :value="cert.not_before" mode="absolute" /></dd>
          <dt>{{ t('fields.not_after') }}</dt>
          <dd><ExpiryText :at="cert.not_after" :warn-days="cert.renew_before_days || 30" /></dd>
          <template v-if="cert.source === 'acme'">
            <dt>{{ t('fields.challenge_type') }}</dt>
            <dd>{{ cert.challenge_type ? enumLabel(cert.challenge_type) : '—' }}</dd>
            <dt>{{ t('fields.dns_provider_id') }}</dt>
            <dd><RefLink :id="cert.dns_provider_id" resource="dns-providers" /></dd>
            <dt>{{ t('fields.acme_email') }}</dt>
            <dd>{{ cert.acme_email || '—' }}</dd>
            <dt>{{ t('fields.ca_url') }}</dt>
            <dd class="mono">{{ cert.ca_url || '—' }}</dd>
          </template>
          <dt>{{ t('fields.auto_renew') }}</dt>
          <dd>
            {{ cert.auto_renew ? `${t('common.on')} · ${t('cert.renewBefore', { n: cert.renew_before_days })}` : t('common.off') }}
          </dd>
          <dt>{{ t('fields.version') }}</dt>
          <dd class="num">{{ cert.version }}</dd>
          <dt>{{ t('fields.updated_at') }}</dt>
          <dd><TimeText :value="cert.updated_at" mode="both" /></dd>
        </dl>

        <NAlert v-if="cert.last_error" type="error" :show-icon="false" :title="t('fields.last_error')" class="mb-5">
          <span class="m-prewrap text-[12.5px]">{{ cert.last_error }}</span>
        </NAlert>

        <section class="mb-5">
          <div class="mb-2 flex items-center justify-between">
            <span class="m-eyebrow">{{ t('cert.certPem') }}</span>
            <NButton v-if="cert.cert_pem" size="tiny" secondary @click="downloadText(`${fileBase}.crt`, cert.cert_pem)">
              <template #icon><Download :size="13" /></template>
              {{ t('cert.downloadCert') }}
            </NButton>
          </div>
          <CodeBlock v-if="cert.cert_pem" :code="cert.cert_pem" max-height="260px" />
          <div v-else class="text-[12.5px] text-ink-3">{{ t('cert.noCertYet') }}</div>
        </section>

        <section v-if="canReadKey">
          <div class="mb-2 flex items-center justify-between">
            <span class="m-eyebrow">{{ t('cert.keyPem') }}</span>
            <div class="flex gap-1">
              <NButton v-if="!keyPem" size="tiny" secondary :loading="keyLoading" @click="loadKey">
                <template #icon><KeyRound :size="13" /></template>
                {{ t('cert.viewKey') }}
              </NButton>
              <NButton v-else size="tiny" secondary @click="downloadText(`${fileBase}.key`, keyPem)">
                <template #icon><Download :size="13" /></template>
                {{ t('cert.downloadKey') }}
              </NButton>
            </div>
          </div>
          <template v-if="keyPem">
            <NAlert type="warning" :show-icon="false" class="mb-2 text-[12.5px]">{{ t('cert.keyWarning') }}</NAlert>
            <CodeBlock :code="keyPem" max-height="220px" />
          </template>
        </section>
      </template>
    </AppDialog>
</template>
