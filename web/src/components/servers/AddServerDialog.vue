<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NModal, NStep, NSteps } from 'naive-ui'
import type { Server } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { isApiError } from '@/api/client'
import { reportError } from '@/services/feedback'
import RefSelect from '@/components/resource/RefSelect.vue'
import InstallCommand from './InstallCommand.vue'

// Add a server in two steps: name it, then copy the one-line agent install
// command. Everything else (quota, port range, roles…) can be set later in
// the server's settings.
const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [Server] }>()
const { t } = useI18n()

const step = ref(1)
const name = ref('')
const region = ref('')
const countryCode = ref('')
const groupId = ref<string | null>(null)
const saving = ref(false)
const errors = ref<Record<string, string>>({})
const created = ref<Server | null>(null)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    step.value = 1
    name.value = ''
    region.value = ''
    countryCode.value = ''
    groupId.value = null
    errors.value = {}
    created.value = null
  },
)

const valid = computed(() => !!name.value.trim())

async function submit() {
  if (!valid.value) {
    errors.value = { name: t('common.required') }
    return
  }
  saving.value = true
  errors.value = {}
  try {
    const s = await resourceApi.create<Server>('servers', {
      name: name.value.trim(),
      region: region.value.trim(),
      country_code: countryCode.value.trim().toUpperCase(),
      group_id: groupId.value,
    })
    created.value = s
    emit('created', s)
    step.value = 2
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
    :title="t('srv.addServer')"
    style="width: min(640px, calc(100vw - 32px))"
    :bordered="false"
    :mask-closable="step === 2 || !name"
    @update:show="emit('update:show', $event)"
  >
    <NSteps :current="step" size="small" class="mb-5">
      <NStep :title="t('srv.add.stepInfo')" />
      <NStep :title="t('srv.add.stepInstall')" />
    </NSteps>

    <NForm v-if="step === 1" label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('fields.name')" required :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
        <NInput v-model:value="name" :placeholder="t('srv.add.namePlaceholder')" />
      </NFormItem>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-[1fr_120px]">
        <NFormItem :label="t('fields.region')" :feedback="errors.region">
          <NInput v-model:value="region" :placeholder="t('srv.add.regionPlaceholder')" />
        </NFormItem>
        <NFormItem :label="t('fields.country_code')" :feedback="errors.country_code">
          <NInput v-model:value="countryCode" class="mono" :maxlength="2" placeholder="JP" />
        </NFormItem>
      </div>
      <NFormItem :label="t('fields.group_id')" :feedback="errors.group_id">
        <RefSelect resource="server-groups" :model-value="groupId" @update:model-value="(v) => (groupId = (v as string | null) ?? null)" />
      </NFormItem>
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving" :disabled="!valid">{{ t('srv.add.next') }}</NButton>
      </div>
    </NForm>

    <template v-else>
      <InstallCommand :server-id="created?.id ?? null" auto @navigate="emit('update:show', false)" />
      <p class="m-0 mt-3 text-[12.5px] text-ink-3">{{ t('srv.add.waitHint') }}</p>
      <div class="mt-4 flex justify-end">
        <NButton type="primary" @click="emit('update:show', false)">{{ t('common.done') }}</NButton>
      </div>
    </template>
  </NModal>
</template>
