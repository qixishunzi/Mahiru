<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect } from 'naive-ui'
import { Search } from '@lucide/vue'
import { logApi, rawLogLines } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import AsyncState from '@/components/common/AsyncState.vue'
import LogTextBox from './LogTextBox.vue'

// The panel's own log, as plain text (the panel keeps the latest lines in memory).
const { t } = useI18n()

const level = ref<string | null>(null)
const q = ref('')
const limit = ref(500)

const state = useAsync(
  async (signal) =>
    rawLogLines(await logApi.panel({ level: level.value ?? undefined, q: q.value.trim() || undefined, limit: limit.value }, signal)),
  { keepData: true },
)
let timer: ReturnType<typeof setTimeout> | null = null
watch([level, limit], () => void state.run())
watch(q, () => {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => void state.run(), 350)
})
// always follows the log
usePolling(() => void state.reload(), 5000)

const levelOptions = computed(() =>
  ['DEBUG', 'INFO', 'WARN', 'ERROR'].map((v) => ({ label: t(`logs.levels.${v}`), value: v.toLowerCase() })),
)
const limitOptions = [200, 500, 1000, 2000].map((v) => ({ label: t('logs.lastN', { n: v }), value: v }))
const lines = computed(() => state.data.value ?? [])
</script>

<template>
  <div class="m-panel overflow-hidden">
    <div class="flex flex-wrap items-center gap-2.5 border-b border-line px-4 py-3">
      <NInput v-model:value="q" size="small" clearable :placeholder="t('logs.search')" class="max-w-full" style="width: 220px">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
      <NSelect v-model:value="level" size="small" clearable :placeholder="t('logs.level')" :options="levelOptions" style="width: 110px" />
      <NSelect v-model:value="limit" size="small" :options="limitOptions" style="width: 120px" :aria-label="t('logs.limit')" />
      <span class="ml-auto text-[12px] text-ink-3">{{ t('logs.entries', { n: lines.length }) }}</span>
    </div>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.data.value ? null : state.error.value"
      :empty="!state.loading.value && !lines.length"
      path="/api/v1/admin/logs"
      @retry="state.run"
    >
      <LogTextBox :lines="lines" />
    </AsyncState>
  </div>
</template>
