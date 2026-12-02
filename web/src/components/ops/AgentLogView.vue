<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput } from 'naive-ui'
import { Search } from '@lucide/vue'
import { adminApi } from '@/api'
import { rawLogLines } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import AsyncState from '@/components/common/AsyncState.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import LogTextBox from './LogTextBox.vue'

// An agent's log as plain text. Agents send their log lines to the panel as
// they run; the panel keeps the latest 2000 lines per server in memory.
const { t } = useI18n()

const serverId = ref<string | null>(null)
const q = ref('')

const state = useAsync(
  async (signal) =>
    serverId.value ? rawLogLines(await adminApi.get<unknown>(`/servers/${serverId.value}/logs`, undefined, { signal })) : [],
  { keepData: true, immediate: false },
)
watch(serverId, () => void state.run())
usePolling(() => {
  if (serverId.value) void state.reload()
}, 5000)

const lines = computed(() => {
  const all = state.data.value ?? []
  const needle = q.value.trim().toLowerCase()
  return needle ? all.filter((l) => l.toLowerCase().includes(needle)) : all
})
</script>

<template>
  <div class="m-panel overflow-hidden">
    <div class="flex flex-wrap items-center gap-2 px-4 py-2.5">
      <div style="width: 200px">
        <RefSelect v-model="serverId" resource="servers" size="small" :placeholder="t('logs.pickServer')" />
      </div>
      <NInput v-model:value="q" size="small" clearable :placeholder="t('logs.search')" style="width: 220px">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
      <span v-if="serverId" class="ml-auto text-[12px] text-ink-3">{{ t('logs.entries', { n: lines.length }) }}</span>
    </div>
    <div v-if="!serverId" class="border-t border-line px-4 py-16 text-center text-[13px] text-ink-3">{{ t('logs.pickServer') }}</div>
    <AsyncState
      v-else
      :loading="state.loading.value && !state.data.value"
      :error="state.data.value ? null : state.error.value"
      path="/api/v1/admin/servers/:id/logs"
      @retry="state.run"
    >
      <LogTextBox :lines="lines" />
    </AsyncState>
  </div>
</template>
