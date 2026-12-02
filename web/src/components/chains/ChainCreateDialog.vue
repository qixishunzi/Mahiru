<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NModal, NSelect } from 'naive-ui'
import type { ForwardChain } from '@/api/types'
import { chainApi } from '@/api/chains'
import { isApiError } from '@/api/client'
import { feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [ForwardChain] }>()
const { t } = useI18n()

const name = ref('')
const entryDomain = ref('')
const remark = ref('')
const errors = ref<Record<string, string>>({})
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (s) {
      name.value = ''
      entryDomain.value = ''
      remark.value = ''
      errors.value = {}
    }
  },
)

// Only port forwarding chains are created here; the backend builds
// server-side proxy chains from landing outbounds and routing.
const modeOptions = [
  { label: enumLabel('port_forward'), value: 'port_forward' },
  { label: enumLabel('proxy_chain'), value: 'proxy_chain', disabled: true },
]

async function submit() {
  if (!name.value.trim()) {
    errors.value = { name: t('common.required') }
    return
  }
  saving.value = true
  try {
    const ch = await chainApi.create({
      name: name.value.trim(),
      mode: 'port_forward',
      entry_domain: entryDomain.value.trim() || undefined,
      remark: remark.value || undefined,
    })
    feedback.success(t('chain.list.created'))
    emit('created', ch)
    emit('update:show', false)
  } catch (e) {
    if (isApiError(e) && e.details.length) errors.value = e.fieldErrors()
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('chain.list.createTitle')"
    style="width: min(480px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('chain.list.name')" required :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
        <NInput v-model:value="name" :maxlength="128" />
      </NFormItem>
      <NFormItem>
        <template #label><FieldLabel :text="t('chain.list.mode')" :help="t('chain.list.modeProxyHint')" /></template>
        <NSelect value="port_forward" :options="modeOptions" />
      </NFormItem>
      <NFormItem
        :label="t('chain.list.entryDomain')"
        :validation-status="errors.entry_domain ? 'error' : undefined"
        :feedback="errors.entry_domain"
      >
        <NInput v-model:value="entryDomain" placeholder="entry.example.com" />
      </NFormItem>
      <NFormItem :label="t('chain.list.remark')">
        <NInput v-model:value="remark" type="textarea" :rows="2" />
      </NFormItem>
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('chain.list.createAndOpen') }}</NButton>
      </div>
    </NForm>
  </NModal>
</template>
