<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput } from 'naive-ui'
import type { SubConfigApi } from '@/api/subconfig'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'

// 编辑配置: the subscription's Mihomo / Clash config as text. The nodes are
// written in by the panel when the subscription is fetched, so the list of
// proxies here stays empty and new nodes still appear.
const props = defineProps<{ api: SubConfigApi; subscriptionId: string | null; name: string }>()
const show = defineModel<boolean>('show', { required: true })
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()

const content = ref('')
const original = ref('')
const own = ref(false)
const loading = ref(false)
const saving = ref(false)

watch(show, async (v) => {
  if (!v || !props.subscriptionId) return
  loading.value = true
  content.value = ''
  try {
    const r = await props.api.config(props.subscriptionId)
    content.value = original.value = r.content
    own.value = r.own
  } catch (e) {
    reportError(e)
    show.value = false
  } finally {
    loading.value = false
  }
})

async function save() {
  if (!props.subscriptionId) return
  saving.value = true
  try {
    await props.api.saveConfig(props.subscriptionId, content.value)
    feedback.success(t('subcfg.saved'))
    emit('saved')
    show.value = false
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}

async function reset() {
  if (!props.subscriptionId) return
  if (!(await confirmDialog({ content: t('subcfg.resetConfirm'), danger: true, positiveText: t('subcfg.reset') }))) return
  try {
    await props.api.resetConfig(props.subscriptionId)
    feedback.success(t('subcfg.resetDone'))
    emit('saved')
    show.value = false
  } catch (e) {
    reportError(e)
  }
}
</script>

<template>
  <AppDialog v-model:show="show" :title="`${t('subcfg.editConfig')} · ${name}`" width="100%" fixed-height>
    <NInput
      v-model:value="content"
      type="textarea"
      :loading="loading"
      :disabled="loading"
      :input-props="{ spellcheck: false, autocapitalize: 'off', autocomplete: 'off' }"
      class="m-cfg-editor"
      :autosize="false"
    />
    <template #footer>
      <div class="flex w-full flex-wrap items-center gap-2">
        <NButton v-if="own" quaternary type="error" @click="reset">{{ t('subcfg.reset') }}</NButton>
        <span class="flex-1" />
        <NButton @click="show = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" :disabled="loading || content === original" @click="save">
          {{ t('common.save') }}
        </NButton>
      </div>
    </template>
  </AppDialog>
</template>

<style scoped>
.m-cfg-editor {
  height: 100%;
  min-height: 360px;
}
.m-cfg-editor :deep(textarea) {
  font-family: var(--font-mono, ui-monospace, monospace);
  font-size: 12.5px;
  line-height: 1.55;
  white-space: pre;
  overflow-wrap: normal;
}
</style>
