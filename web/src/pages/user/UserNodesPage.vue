<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect, NSwitch, NTag } from 'naive-ui'
import { Search } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import type { UserNodeView } from '@/api/types'
import { useAsync, usePolling } from '@/composables/useAsync'
import { formatNodeLatency } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import { flagEmoji } from '@/components/user/clientLinks'
import { protocolName } from '@/components/network/display'

const { t } = useI18n()
const state = useAsync((s) => ucApi.nodes(s), { keepData: true })
usePolling(() => void state.reload(), 60000)

const q = ref('')
const region = ref<string | null>(null)
const protocol = ref<string | null>(null)
const healthyOnly = ref(false)

const all = computed<UserNodeView[]>(() =>
  [...(state.data.value ?? [])].sort((a, b) => a.region.localeCompare(b.region) || a.name.localeCompare(b.name)),
)
const regions = computed(() => [...new Set(all.value.map((n) => n.region).filter(Boolean))].sort())
const protocols = computed(() => [...new Set(all.value.map((n) => n.protocol).filter(Boolean))].sort())

const filtered = computed(() => {
  const needle = q.value.trim().toLowerCase()
  return all.value.filter((n) => {
    if (region.value && n.region !== region.value) return false
    if (protocol.value && n.protocol !== protocol.value) return false
    if (healthyOnly.value && (n.health !== 'healthy' || n.maintenance)) return false
    if (!needle) return true
    return [n.name, n.region, n.country_code, n.protocol, protocolName(n.protocol), ...(n.tags ?? [])].some((s) => s?.toLowerCase().includes(needle))
  })
})

function latencyText(n: UserNodeView): string {
  return formatNodeLatency({
    health: n.health,
    health_at: n.health ? '1' : null,
    latency_ms: n.latency_ms,
  })
}

function latencyClass(n: UserNodeView): string {
  if (!n.health && !n.latency_ms) return 'text-ink-3'
  if (n.latency_ms <= 0) return n.health === 'healthy' ? 'text-ok' : 'text-ink-3'
  if (n.latency_ms < 150) return 'text-ok'
  if (n.latency_ms < 300) return 'text-warn'
  return 'text-bad'
}
</script>

<template>
  <div>
    <PageHeader :title="t('uc.nodes.title')">
      <span v-if="state.data.value" class="num text-[12.5px] text-ink-3">{{ t('uc.nodes.count', { n: filtered.length }) }}</span>
    </PageHeader>

    <div v-if="all.length" class="mb-4 flex flex-wrap items-center gap-2">
      <NInput v-model:value="q" clearable :placeholder="t('uc.nodes.search')" class="w-full sm:!w-[260px]">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
      <NSelect
        v-model:value="region"
        clearable
        :placeholder="t('uc.nodes.allRegions')"
        :options="regions.map((r) => ({ label: r, value: r }))"
        style="width: 160px"
      />
      <NSelect
        v-model:value="protocol"
        clearable
        :placeholder="t('uc.nodes.allProtocols')"
        :options="protocols.map((p) => ({ label: protocolName(p), value: p }))"
        style="width: 160px"
      />
      <label class="ml-1 inline-flex items-center gap-2 text-[13px] text-ink-2">
        <NSwitch v-model:value="healthyOnly" size="small" />
        {{ t('uc.nodes.onlyHealthy') }}
      </label>
    </div>

    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.data.value ? null : state.error.value"
      :empty="!!state.data.value && !all.length"
      :empty-title="t('uc.nodes.noNodes')"
      :empty-hint="t('uc.nodes.noNodesHint')"
      path="/api/v1/user/nodes"
      class="min-h-[120px]"
      @retry="state.run"
    >
      <div v-if="!filtered.length" class="m-panel py-10 text-center text-[13px] text-ink-3">{{ t('uc.nodes.noMatch') }}</div>
      <ul v-else class="m-0 grid list-none grid-cols-1 gap-4 p-0 sm:grid-cols-2 lg:grid-cols-3">
        <li v-for="n in filtered" :key="n.id" class="m-panel flex flex-col gap-3.5 p-5" :class="n.maintenance ? 'opacity-70' : ''">
          <div class="flex items-start justify-between gap-2">
            <div class="flex min-w-0 items-center gap-2">
              <span v-if="flagEmoji(n.country_code)" class="text-[18px] leading-none" aria-hidden="true">{{ flagEmoji(n.country_code) }}</span>
              <div class="min-w-0">
                <div class="truncate text-[14px] font-medium text-ink" :title="n.name">{{ n.name }}</div>
                <div class="truncate text-[12px] text-ink-3">{{ n.region || n.country_code || '—' }}</div>
              </div>
            </div>
            <StatusTag v-if="n.maintenance" value="maintenance" :label="t('uc.nodes.maintenance')" />
            <StatusTag v-else :value="n.health || 'unknown'" :label="n.health ? enumLabel(n.health) : t('uc.nodes.healthUnknown')" />
          </div>
          <div class="flex flex-wrap items-center gap-1.5">
            <NTag size="small" :bordered="false">{{ protocolName(n.protocol) || '—' }}</NTag>
            <NTag v-for="tag in (n.tags ?? []).slice(0, 4)" :key="tag" size="small" :bordered="false">{{ tag }}</NTag>
            <span class="ml-auto inline-flex items-baseline gap-1 text-[12px]">
              <span class="text-ink-3">{{ t('uc.nodes.latency') }}</span>
              <span class="num font-medium" :class="latencyClass(n)">{{ latencyText(n) }}</span>
            </span>
          </div>
        </li>
      </ul>
    </AsyncState>
  </div>
</template>
