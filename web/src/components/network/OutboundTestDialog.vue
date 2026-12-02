<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NFormItem, NInput, NModal } from 'naive-ui'
import type { AgentTask, Outbound } from '@/api/types'
import { networkApi } from '@/api/network'
import { errorMessage } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'
import TaskProgress from './TaskProgress.vue'

// Runs a real connection test through an outbound on a chosen server
// (POST /outbounds/{id}/test → AgentTask) and follows the task.

const props = defineProps<{ show: boolean; outbound: Outbound | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; finished: [AgentTask] }>()
const { t } = useI18n()

const serverId = ref<string | null>(null)
const probeUrl = ref('')
const running = ref(false)
const error = ref('')
const task = shallowRef<AgentTask | null>(null)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    serverId.value = props.outbound?.server_id ?? null
    probeUrl.value = ''
    error.value = ''
    task.value = null
  },
)

async function run() {
  if (!props.outbound) return
  running.value = true
  error.value = ''
  try {
    task.value = await networkApi.testOutbound(props.outbound.id, {
      server_id: serverId.value ?? undefined,
      probe_url: probeUrl.value.trim() || undefined,
    })
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    running.value = false
  }
}
const PROBE_URL_HINT = 'https://www.gstatic.com/generate_204'
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('outb.testTitle', { name: outbound?.name ?? '' })"
    style="width: min(520px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <div v-if="!task" class="flex flex-col">
      <NFormItem>
        <template #label
          ><FieldLabel :text="t('outb.testServer')" :help="outbound?.server_id ? t('outb.testServerBound') : t('outb.testServerHint')"
        /></template>
        <RefSelect
          resource="servers"
          :model-value="serverId"
          :disabled="!!outbound?.server_id"
          @update:model-value="(v) => (serverId = (v as string | null) ?? null)"
        />
      </NFormItem>
      <NFormItem>
        <template #label><FieldLabel :text="t('outb.probeUrl')" :help="t('outb.probeUrlHint')" /></template>
        <NInput v-model:value="probeUrl" :placeholder="PROBE_URL_HINT" />
      </NFormItem>
      <NAlert v-if="error" type="error" :show-icon="false" class="mb-3">{{ error }}</NAlert>
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="running" :disabled="!serverId" @click="run">{{ t('outb.testRun') }}</NButton>
      </div>
    </div>
    <div v-else-if="task" class="flex flex-col gap-4">
      <TaskProgress :task-id="task.id" :initial="task" @done="(tk) => emit('finished', tk)" />
      <div class="flex justify-end gap-2">
        <NButton @click="task = null">{{ t('outb.testAgain') }}</NButton>
        <NButton type="primary" @click="emit('update:show', false)">{{ t('common.close') }}</NButton>
      </div>
    </div>
  </NModal>
</template>
