<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NFormItem, NInput, NModal, NRadioButton, NRadioGroup, NSelect } from 'naive-ui'
import type { Outbound } from '@/api/types'
import { landingOutbound, networkApi } from '@/api/network'
import { isApiError } from '@/api/client'
import { errorMessage } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'
import RefLink from '@/components/common/RefLink.vue'

// "一键落地": creates (or reuses) an inbound on the landing server, an isolated
// internal link credential and an outbound pointing to it (POST /outbounds/landing).

const props = defineProps<{ show: boolean; serverId?: string | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [Outbound] }>()
const { t } = useI18n()

const name = ref('')
const entry = ref<string | null>(null)
const landing = ref<string | null>(null)
const mode = ref<'auto' | 'existing'>('auto')
const protocol = ref<string>('')
const inboundId = ref<string | null>(null)
const address = ref('')
const submitting = ref(false)
const error = ref('')
const fieldErrors = ref<Record<string, string>>({})
const result = shallowRef<Outbound | null>(null)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    name.value = ''
    entry.value = props.serverId ?? null
    landing.value = null
    mode.value = 'auto'
    protocol.value = ''
    inboundId.value = null
    address.value = ''
    error.value = ''
    fieldErrors.value = {}
    result.value = null
  },
  { immediate: true },
)

watch(landing, () => {
  inboundId.value = null
})

async function submit() {
  if (!landing.value) return
  submitting.value = true
  error.value = ''
  fieldErrors.value = {}
  try {
    const r = await networkApi.landing({
      name: name.value.trim() || undefined,
      entry_server_id: entry.value ?? undefined,
      landing_server_id: landing.value,
      inbound_id: mode.value === 'existing' ? (inboundId.value ?? undefined) : undefined,
      protocol: mode.value === 'auto' && protocol.value ? protocol.value : undefined,
      address: address.value.trim() || undefined,
    })
    result.value = landingOutbound(r)
    emit('created', result.value)
  } catch (e) {
    if (isApiError(e)) fieldErrors.value = e.fieldErrors()
    error.value = errorMessage(e)
  } finally {
    submitting.value = false
  }
}

const fe = (k: string) => fieldErrors.value[k]
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('outb.landingTitle')"
    style="width: min(560px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <template v-if="!result">
      <NFormItem :validation-status="fe('entry_server_id') ? 'error' : undefined" :feedback="fe('entry_server_id')">
        <template #label><FieldLabel :text="t('outb.entryServer')" :help="t('outb.entryServerHint')" /></template>
        <RefSelect
          resource="servers"
          :model-value="entry"
          :placeholder="t('outb.entryAny')"
          @update:model-value="(v) => (entry = (v as string | null) ?? null)"
        />
      </NFormItem>
      <NFormItem
        :label="t('outb.landingServer')"
        required
        :validation-status="fe('landing_server_id') ? 'error' : undefined"
        :feedback="fe('landing_server_id')"
      >
        <RefSelect
          resource="servers"
          :model-value="landing"
          :exclude="entry ? [entry] : []"
          @update:model-value="(v) => (landing = (v as string | null) ?? null)"
        />
      </NFormItem>
      <NFormItem :label="t('outb.landingMode')">
        <NRadioGroup v-model:value="mode" size="small">
          <NRadioButton value="auto">{{ t('outb.modeAuto') }}</NRadioButton>
          <NRadioButton value="existing">{{ t('outb.modeExisting') }}</NRadioButton>
        </NRadioGroup>
      </NFormItem>
      <NFormItem v-if="mode === 'auto'" :validation-status="fe('protocol') ? 'error' : undefined" :feedback="fe('protocol')">
        <template #label><FieldLabel :text="t('outb.landingProtocol')" :help="t('outb.landingProtocolHint')" /></template>
        <NSelect
          v-model:value="protocol"
          :options="[
            { label: t('outb.protoDefault'), value: '' },
            { label: 'Shadowsocks 2022', value: 'shadowsocks' },
            { label: 'VLESS + REALITY', value: 'vless' },
          ]"
        />
      </NFormItem>
      <NFormItem v-else required :validation-status="fe('inbound_id') ? 'error' : undefined" :feedback="fe('inbound_id')">
        <template #label><FieldLabel :text="t('outb.landingInbound')" :help="t('outb.landingInboundHint')" /></template>
        <RefSelect
          resource="inbounds"
          :model-value="inboundId"
          :filters="{ server_id: landing ?? undefined }"
          :disabled="!landing"
          @update:model-value="(v) => (inboundId = (v as string | null) ?? null)"
        />
      </NFormItem>
      <NFormItem>
        <template #label><FieldLabel :text="t('outb.address')" :help="t('outb.addressHint')" /></template>
        <NInput v-model:value="address" placeholder="10.0.0.2" />
      </NFormItem>
      <NFormItem>
        <template #label><FieldLabel :text="t('fields.name')" :help="t('outb.landingNameHint')" /></template>
        <NInput v-model:value="name" />
      </NFormItem>
      <NAlert v-if="error" type="error" :show-icon="false" class="mb-3">{{ error }}</NAlert>
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="submitting" :disabled="!landing || (mode === 'existing' && !inboundId)" @click="submit">
          {{ t('outb.landingSubmit') }}
        </NButton>
      </div>
    </template>
    <template v-else>
      <NAlert type="success" :show-icon="false" class="mb-4">{{ t('outb.landingCreated', { name: result.name }) }}</NAlert>
      <dl class="m-kv mb-4">
        <dt>{{ t('fields.name') }}</dt>
        <dd><RefLink :id="result.id" resource="outbounds" :label="result.name" /></dd>
        <dt>{{ t('fields.tag') }}</dt>
        <dd class="mono">{{ result.tag }}</dd>
        <dt>{{ t('fields.landing_server_id') }}</dt>
        <dd><RefLink :id="result.landing_server_id" resource="servers" /></dd>
        <dt>{{ t('fields.landing_inbound_id') }}</dt>
        <dd><RefLink :id="result.landing_inbound_id" resource="inbounds" /></dd>
        <dt>{{ t('outb.entryServer') }}</dt>
        <dd>
          <RefLink v-if="result.server_id" :id="result.server_id" resource="servers" />
          <span v-else class="text-ink-3">{{ t('outb.global') }}</span>
        </dd>
      </dl>
      <div class="flex justify-end">
        <NButton type="primary" @click="emit('update:show', false)">{{ t('common.done') }}</NButton>
      </div>
    </template>
  </NModal>
</template>
