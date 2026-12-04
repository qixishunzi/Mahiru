<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput } from 'naive-ui'
import { panelProxyApi } from '@/api/system'
import { ApiError } from '@/api/client'
import { feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()

const url = ref('')
const target = ref('')
const error = ref('')
const saving = ref(false)

const isIP = (u: string) => /^https?:\/\/(\[[0-9a-f:]+\]|\d{1,3}(\.\d{1,3}){3})(:\d+)?\/?$/i.test(u)

watch(
  () => props.show,
  async (s) => {
    if (!s) return
    error.value = ''
    try {
      const v = await panelProxyApi.get()
      target.value = v.target
      url.value = v.public_url && !isIP(v.public_url) ? v.public_url : ''
    } catch (e) {
      reportError(e)
    }
  },
  { immediate: true },
)
watch(url, () => {
  error.value = ''
})

async function save() {
  saving.value = true
  error.value = ''
  try {
    const r = await panelProxyApi.apply(url.value.trim())
    feedback.success(t('panelProxy.saved'))
    emit('update:show', false)
    if (r.public_url !== location.origin) {
      setTimeout(() => {
        location.href = r.public_url + location.pathname
      }, 1200)
    }
  } catch (e) {
    if (e instanceof ApiError && e.code === 'unreachable') error.value = t('panelProxy.unreachable')
    else if (e instanceof ApiError && e.code === 'validation_failed') error.value = t('panelProxy.invalid')
    else reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AppDialog :show="show" :title="t('panelProxy.title')" :width="520" @update:show="emit('update:show', $event)">
    <div class="flex flex-col gap-3">
      <div>
        <div class="mb-1 text-[13px] text-ink-2">{{ t('panelProxy.url') }}</div>
        <NInput v-model:value="url" placeholder="https://panel.example.com" @keyup.enter="save" />
        <div v-if="error" class="mt-1 text-[12px] text-bad">{{ error }}</div>
      </div>
      <div v-if="target">
        <div class="mb-1 text-[13px] text-ink-2">{{ t('panelProxy.target') }}</div>
        <CodeBlock :code="target" />
      </div>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" :disabled="!url.trim()" @click="save">{{ t('common.confirm') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
