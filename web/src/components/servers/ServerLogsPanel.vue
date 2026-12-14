<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NRadioButton, NRadioGroup } from 'naive-ui'
import { Search } from '@lucide/vue'
import { serverApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import AsyncState from '@/components/common/AsyncState.vue'
import CopyText from '@/components/common/CopyText.vue'

const props = defineProps<{ serverId: string }>()
const { t } = useI18n()
const source = ref<'agent' | 'xray'>('agent')
const state = useAsync((signal) => serverApi.agentLogs(props.serverId, source.value, signal), { keepData: true })
const q = ref('')

watch([() => props.serverId, source], () => void state.run())
usePolling(() => void state.reload(), 10000)

const lines = computed(() => {
  const all = state.data.value?.lines ?? []
  const needle = q.value.trim().toLowerCase()
  return needle ? all.filter((l) => l.toLowerCase().includes(needle)) : all
})
</script>

<template>
  <section class="m-panel p-5">
    <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
      <NRadioGroup v-model:value="source" size="small">
        <NRadioButton value="agent">{{ t('logs.sourceAgent') }}</NRadioButton>
        <NRadioButton value="xray">{{ t('logs.sourceXray') }}</NRadioButton>
      </NRadioGroup>
      <div class="flex flex-wrap items-center gap-2">
        <NInput v-model:value="q" size="small" clearable :placeholder="t('logs.search')" style="width: 200px">
          <template #prefix><Search :size="14" class="text-ink-3" /></template>
        </NInput>
      </div>
    </div>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :empty="!!state.data.value && !lines.length"
      :empty-title="t('srv.noLogs')"
      empty-hint=""
      :path="`/api/v1/admin/servers/${serverId}/logs?source=${source}`"
      compact
      @retry="state.run"
    >
      <div class="mb-1 flex items-center justify-between text-[12px] text-ink-3">
        <span class="num">{{ t('srv.lines', { n: lines.length }) }}</span>
        <CopyText :text="lines.join('\n')" icon-only />
      </div>
      <pre class="m-code m-0" style="max-height: 65vh; white-space: pre-wrap; overflow-wrap: anywhere">{{ lines.join('\n') }}</pre>
    </AsyncState>
  </section>
</template>
