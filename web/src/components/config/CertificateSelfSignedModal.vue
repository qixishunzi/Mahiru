<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NInputNumber } from 'naive-ui'
import type { Certificate } from '@/api/types'
import { configApi } from '@/api/config'
import { isApiError } from '@/api/client'
import { feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'
import FieldLabel from '@/components/common/FieldLabel.vue'
import TagsInput from '@/components/resource/TagsInput.vue'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; done: [Certificate] }>()
const { t } = useI18n()

const name = ref('')
const domains = ref<string[]>([])
const days = ref<number>(825)
const errors = ref<Record<string, string>>({})
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    name.value = ''
    domains.value = []
    days.value = 825
    errors.value = {}
  },
)

async function submit() {
  if (saving.value) return
  const e: Record<string, string> = {}
  const cleaned = domains.value.map((d) => d.trim()).filter(Boolean)
  if (!cleaned.length) e.domains = t('common.required')
  errors.value = e
  if (Object.keys(e).length) return

  saving.value = true
  try {
    const created = await configApi.createSelfSignedCertificate({
      name: name.value.trim() || undefined,
      domains: cleaned,
      days: days.value || 825,
    })
    feedback.success(t('cert.selfSignedCreated'))
    emit('done', created)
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
  <AppDialog
    :show="show"
    :title="t('cert.selfSignedTitle')"
    :width="520"
    :mask-closable="!saving"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('fields.name')" :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
        <NInput v-model:value="name" :placeholder="domains[0] || ''" />
      </NFormItem>
      <NFormItem required :validation-status="errors.domains ? 'error' : undefined" :feedback="errors.domains">
        <template #label><FieldLabel :text="t('fields.domains')" :help="t('cert.selfSignedDomainsHint')" /></template>
        <TagsInput v-model="domains" placeholder="node.internal / 10.0.0.1" />
      </NFormItem>
      <NFormItem :label="t('cert.selfSignedDays')" :validation-status="errors.days ? 'error' : undefined" :feedback="errors.days">
        <NInputNumber v-model:value="days" :min="1" :max="3650" :precision="0" class="w-full" />
      </NFormItem>
      <button type="submit" hidden />
    </NForm>
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton :disabled="saving" @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" @click="submit">{{ t('cert.selfSigned') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
