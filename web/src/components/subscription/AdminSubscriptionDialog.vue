<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NInput, NSwitch } from 'naive-ui'
import { resourceApi } from '@/api/resources'
import { useAuthStore } from '@/stores/auth'
import { feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'
import AdminTemplateChoice from '@/components/templates/AdminTemplateChoice.vue'

// The administrator's own subscription: a new one or the name and templates
// of an existing one.
const props = defineProps<{
  subscriptionId?: string
  name?: string
  value?: Record<string, string> | null
  enabled?: boolean
  ownConfig?: boolean
}>()
const show = defineModel<boolean>('show', { required: true })
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()
const auth = useAuthStore()

const creating = computed(() => !props.subscriptionId)
const subName = ref('')
const choice = ref<Record<string, string>>({})
const isEnabled = ref(true)
watch(
  show,
  (open) => {
    if (!open) return
    subName.value = props.name ?? ''
    choice.value = { ...(props.value ?? {}) }
    isEnabled.value = props.enabled ?? true
  },
  { immediate: true },
)

const saving = ref(false)
async function save() {
  if (saving.value || !subName.value.trim() || !auth.me) return
  saving.value = true
  try {
    if (creating.value) {
      await resourceApi.create('subscriptions', {
        owner_kind: 'admin',
        owner_id: auth.me.id,
        name: subName.value.trim(),
        template_ids: choice.value,
        enabled: isEnabled.value,
      })
    } else {
      await resourceApi.update('subscriptions', props.subscriptionId as string, {
        name: subName.value.trim(),
        template_ids: choice.value,
        enabled: isEnabled.value,
      })
    }
    feedback.success(t('uc.tpl.saved'))
    emit('saved')
    show.value = false
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AppDialog v-model:show="show" :title="creating ? t('uc.subs.create') : t('uc.subs.settings')" :width="480">
    <div class="flex flex-col gap-3">
      <NInput v-model:value="subName" :placeholder="t('uc.subs.name')" maxlength="128" />
      <NAlert v-if="!creating && ownConfig" type="warning" :show-icon="false">{{ t('sub.ownConfigNotice') }}</NAlert>
      <AdminTemplateChoice v-if="show" :key="subscriptionId ?? 'new'" v-model="choice" />
      <label v-if="!creating" class="flex items-center gap-2 text-[13px] text-ink-2">
        <NSwitch v-model:value="isEnabled" size="small" />
        {{ t('uc.subs.enabled') }}
      </label>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton @click="show = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :disabled="!subName.trim()" :loading="saving" @click="save">{{ t('common.save') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
