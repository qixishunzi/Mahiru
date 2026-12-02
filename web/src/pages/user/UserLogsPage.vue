<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ucApi } from '@/api/userCenter'
import { useAsync } from '@/composables/useAsync'
import { formatBytes, formatDateTime } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import TimeText from '@/components/common/TimeText.vue'

// 日志: how much each client IP used in the current period.
const { t } = useI18n()
const state = useAsync((s) => ucApi.trafficIPs(s))
const ips = computed(() => state.data.value?.ips ?? [])
const total = computed(() => ips.value.reduce((a, r) => a + r.up + r.down, 0))
</script>

<template>
  <div>
    <PageHeader :title="t('uc.logs.title')">
      <template #meta>
        <span v-if="state.data.value" class="text-[12.5px] text-ink-3">
          {{ t('uc.logs.since', { from: formatDateTime(state.data.value.from, false) }) }} · {{ formatBytes(total) }}
        </span>
      </template>
    </PageHeader>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :empty="!!state.data.value && !ips.length"
      :empty-title="t('uc.logs.empty')"
      empty-hint=""
      path="/api/v1/user/traffic/ips"
      @retry="state.run"
    >
      <ul class="m-panel m-0 list-none divide-y divide-line p-0">
        <li v-for="r in ips" :key="r.ip" class="flex flex-col gap-1 px-4 py-3">
          <div class="flex min-w-0 items-center gap-3">
            <span class="mono min-w-0 flex-1 truncate text-[13.5px] font-medium text-ink">{{ r.ip }}</span>
            <span class="num flex-none text-[14px] font-semibold text-ink">{{ formatBytes(r.up + r.down) }}</span>
          </div>
          <div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 text-[12px] text-ink-3">
            <span class="num">↑{{ formatBytes(r.up) }} ↓{{ formatBytes(r.down) }}</span>
            <span v-if="r.nodes.length" class="min-w-0 truncate">{{ r.nodes.join('、') }}</span>
            <span class="ml-auto">{{ t('uc.logs.last') }} <TimeText :value="r.last_at" /></span>
          </div>
        </li>
      </ul>
    </AsyncState>
  </div>
</template>
