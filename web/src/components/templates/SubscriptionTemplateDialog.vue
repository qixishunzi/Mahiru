<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NInput } from 'naive-ui'
import { ucTemplateApi, type UserTemplateList } from '@/api/templates'
import { ucApi } from '@/api/userCenter'
import { feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'
import TemplateChoiceFields from './TemplateChoiceFields.vue'

// A user's subscription: a new one (name and templates) or an existing one
// (rename, change templates).
const props = defineProps<{
  subscriptionId?: string
  name?: string
  value?: Record<string, string> | null
  ownConfig?: boolean
}>()
const show = defineModel<boolean>('show', { required: true })
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()

const creating = computed(() => !props.subscriptionId)
const data = ref<UserTemplateList | null>(null)
const subName = ref('')
const choice = ref<Record<string, string>>({})
watch(
  show,
  async (open) => {
    if (!open) return
    subName.value = props.name ?? ''
    choice.value = { ...(props.value ?? {}) }
    try {
      data.value = await ucTemplateApi.list()
    } catch (e) {
      reportError(e)
    }
  },
  { immediate: true },
)

const saving = ref(false)
async function save() {
  if (saving.value || !subName.value.trim()) return
  saving.value = true
  let renamed = false
  try {
    if (creating.value) {
      await ucApi.createSubscription(subName.value.trim(), choice.value)
    } else {
      const id = props.subscriptionId as string
      if (subName.value.trim() !== props.name) {
        await ucApi.renameSubscription(id, subName.value.trim())
        renamed = true
      }
      await ucTemplateApi.choose(id, choice.value)
    }
    feedback.success(t('uc.tpl.saved'))
    emit('saved')
    show.value = false
  } catch (e) {
    if (renamed) emit('saved')
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AppDialog v-model:show="show" :title="creating ? t('uc.subs.create') : t('uc.subs.settings')" :width="480">
    <div class="flex flex-col gap-3">
      <NInput v-model:value="subName" :placeholder="t('uc.subs.name')" maxlength="64" />
      <NAlert v-if="!creating && ownConfig" type="warning" :show-icon="false">{{ t('sub.ownConfigNotice') }}</NAlert>
      <TemplateChoiceFields
        v-if="show"
        :key="subscriptionId ?? 'new'"
        v-model="choice"
        :formats="data?.formats ?? []"
        :templates="data?.templates ?? []"
      />
    </div>
    <template #footer>
      <div class="flex w-full items-center gap-2">
        <RouterLink :to="{ name: 'user-templates' }" class="m-link text-[13px]" @click="show = false">{{ t('uc.tpl.manage') }}</RouterLink>
        <span class="flex-1" />
        <NButton @click="show = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :disabled="!subName.trim()" :loading="saving" @click="save">{{ t('common.save') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
