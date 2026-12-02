<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave } from 'vue-router'
import { NButton, NInput, NSwitch, NTag } from 'naive-ui'
import { Save } from '@lucide/vue'
import type { SubscriptionTemplate } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { templateApi, type FileFormatInfo } from '@/api/templates'
import { useAuthStore } from '@/stores/auth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import TemplateCodeEditor from './TemplateCodeEditor.vue'

// Administrator editor of a config file template.
const props = defineProps<{ template: SubscriptionTemplate }>()
const emit = defineEmits<{ saved: [SubscriptionTemplate] }>()
const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('sub_templates:write'))

interface Draft {
  name: string
  remark: string
  content: string
  user_visible: boolean
  is_default: boolean
}
const toDraft = (x: SubscriptionTemplate): Draft => ({
  name: x.name,
  remark: x.remark ?? '',
  content: x.content ?? '',
  user_visible: !!x.user_visible,
  is_default: !!x.is_default,
})
const draft = ref<Draft>(toDraft(props.template))
const original = ref<Draft>(toDraft(props.template))
watch(
  () => props.template,
  (x) => {
    draft.value = toDraft(x)
    original.value = toDraft(x)
  },
)
const patch = computed(() => {
  const out: Record<string, unknown> = {}
  for (const k of Object.keys(draft.value) as (keyof Draft)[]) {
    if (draft.value[k] !== original.value[k]) out[k] = draft.value[k]
  }
  return out
})
const dirty = computed(() => Object.keys(patch.value).length > 0)

const formats = ref<FileFormatInfo[]>([])
onMounted(async () => {
  formats.value = await templateApi.formats().catch(() => [])
})
const formatName = computed(() => formats.value.find((f) => f.format === props.template.format)?.name ?? props.template.format)

const saving = ref(false)
async function save() {
  if (!dirty.value || saving.value || !canWrite.value) return
  saving.value = true
  try {
    const saved = await resourceApi.update<SubscriptionTemplate>('subscription-templates', props.template.id, patch.value)
    emit('saved', saved)
    feedback.success(t('ftpl.saved'))
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}

function onKey(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
    e.preventDefault()
    void save()
  }
}
function onBeforeUnload(e: BeforeUnloadEvent) {
  if (dirty.value) e.preventDefault()
}
onMounted(() => {
  window.addEventListener('keydown', onKey)
  window.addEventListener('beforeunload', onBeforeUnload)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('beforeunload', onBeforeUnload)
})
onBeforeRouteLeave(async () => (dirty.value ? confirmDialog({ content: t('tpl.leaveConfirm') }) : true))
</script>

<template>
  <div class="flex flex-col gap-3">
    <PageHeader :title="draft.name || t('ftpl.title')" :back="{ name: 'subscription-templates' }">
      <template #badge>
        <NTag size="small" :bordered="false">{{ formatName }}</NTag>
        <NTag v-if="template.builtin" size="small" :bordered="false">{{ t('ftpl.builtin') }}</NTag>
        <span class="num text-[12px] text-ink-3">v{{ template.version }}</span>
        <NTag v-if="dirty" size="small" type="warning" :bordered="false">{{ t('tpl.unsaved') }}</NTag>
      </template>
      <NButton v-if="canWrite" type="primary" :disabled="!dirty" :loading="saving" :title="t('tpl.saveShortcut')" @click="save">
        <template #icon><Save :size="15" /></template>
        {{ t('ftpl.save') }}
      </NButton>
    </PageHeader>
    <section class="m-panel flex flex-col gap-3 p-4">
      <div class="grid grid-cols-1 gap-3 md:grid-cols-[1fr_1.4fr_auto_auto] md:items-center">
        <NInput v-model:value="draft.name" :placeholder="t('ftpl.name')" maxlength="128" :disabled="!canWrite" />
        <NInput v-model:value="draft.remark" :placeholder="t('ftpl.remark')" maxlength="255" :disabled="!canWrite" />
        <label v-if="!template.owner_user_id" class="flex items-center gap-2 text-[13px] text-ink-2">
          <NSwitch v-model:value="draft.user_visible" size="small" :disabled="!canWrite" />
          {{ t('ftpl.visible') }}
        </label>
        <label v-if="!template.owner_user_id" class="flex items-center gap-2 text-[13px] text-ink-2">
          <NSwitch v-model:value="draft.is_default" size="small" :disabled="!canWrite" />
          {{ t('ftpl.isDefault') }}
        </label>
      </div>
      <TemplateCodeEditor
        v-model:content="draft.content"
        :format="template.format"
        :formats="formats"
        :preview="(i) => templateApi.preview(i)"
        :readonly="!canWrite"
      />
    </section>
  </div>
</template>
