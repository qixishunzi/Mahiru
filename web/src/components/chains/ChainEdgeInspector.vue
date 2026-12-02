<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NFormItem, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import { Trash2 } from '@lucide/vue'
import type { ChainEdge, ChainEdgeStatus, ChainIssue, ChainNode } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import { formatLatency, formatPercent } from '@/utils/format'
import RefSelect from '@/components/resource/RefSelect.vue'
import ChainIssueList from './ChainIssueList.vue'
import { EDGE_PROTOCOLS, STRATEGIES } from './chainModel'

const props = defineProps<{
  edge: ChainEdge
  from: ChainNode | undefined
  to: ChainNode | undefined
  issues: ChainIssue[]
  live: ChainEdgeStatus | null
  liveOn: boolean
  readonly: boolean
}>()
const emit = defineEmits<{ update: [patch: Partial<ChainEdge>, coalesce?: string]; remove: [] }>()
const { t } = useI18n()

const key = (f: string) => `edge:${props.edge.id}:${f}`
const protocolOptions = computed(() => EDGE_PROTOCOLS.map((p) => ({ label: enumLabel(p), value: p })))
const strategyOptions = computed(() => STRATEGIES.map((s) => ({ label: enumLabel(s), value: s })))
const nodeName = (n: ChainNode | undefined) => (n ? n.label || `${enumLabel(n.kind)} · ${n.id}` : '—')
</script>

<template>
  <div class="flex flex-col gap-1">
    <div class="flex items-center justify-between gap-2">
      <div class="m-eyebrow">
        {{ t('chain.edge.title') }} · <span class="mono normal-case">{{ edge.id }}</span>
      </div>
      <NButton v-if="!readonly" size="tiny" quaternary type="error" @click="emit('remove')">
        <template #icon><Trash2 :size="13" /></template>
        {{ t('chain.edge.deleteEdge') }}
      </NButton>
    </div>
    <div class="mb-2 text-[13px] text-ink">
      <span class="font-medium">{{ nodeName(from) }}</span>
      <span class="mx-1.5 text-ink-3">→</span>
      <span class="font-medium">{{ nodeName(to) }}</span>
    </div>

    <ChainIssueList v-if="issues.length" :issues="issues" compact class="mb-2" />

    <NFormItem :label="t('chain.edge.protocol')" :show-feedback="false" class="mb-3">
      <NSelect
        :value="edge.protocol || 'tcp'"
        size="small"
        :options="protocolOptions"
        :disabled="readonly"
        @update:value="(v: string) => emit('update', { protocol: v })"
      />
    </NFormItem>
    <NFormItem :label="t('chain.edge.strategy')" :show-feedback="false" class="mb-3">
      <NSelect
        :value="edge.strategy || null"
        size="small"
        clearable
        :placeholder="t('chain.edge.strategyAuto')"
        :options="strategyOptions"
        :disabled="readonly"
        @update:value="(v: string | null) => emit('update', { strategy: v ?? '' })"
      />
    </NFormItem>
    <NFormItem :label="t('chain.edge.lbPolicy')" :show-feedback="false" class="mb-3">
      <RefSelect
        resource="lb-policies"
        size="small"
        :model-value="edge.lb_policy_id ?? null"
        :disabled="readonly"
        @update:model-value="(v) => emit('update', { lb_policy_id: (v as string | null) || undefined })"
      />
    </NFormItem>
    <NFormItem class="mb-1">
      <template #label><FieldLabel :text="t('chain.edge.backup')" :help="t('chain.edge.backupHint')" /></template>
      <NSwitch :value="!!edge.backup" :disabled="readonly" @update:value="(v: boolean) => emit('update', { backup: v })" />
    </NFormItem>
    <NFormItem :label="t('chain.edge.connectTimeout')" :show-feedback="false" class="mb-3">
      <NInputNumber
        :value="edge.connect_timeout_ms ?? 0"
        size="small"
        :min="0"
        :step="500"
        :disabled="readonly"
        class="w-full"
        @update:value="(v: number | null) => emit('update', { connect_timeout_ms: v ?? 0 }, key('timeout'))"
      />
    </NFormItem>
    <NFormItem class="mb-1">
      <template #label><FieldLabel :text="t('chain.edge.targetPort')" :help="t('chain.edge.targetPortHint')" /></template>
      <NInputNumber
        :value="edge.target_port ?? 0"
        size="small"
        :min="0"
        :max="65535"
        :disabled="readonly"
        class="w-full"
        @update:value="(v: number | null) => emit('update', { target_port: v ?? 0 }, key('target_port'))"
      />
    </NFormItem>

    <div v-if="liveOn" class="mt-1 rounded-md border border-line bg-surface-2 p-2.5 text-[12px]">
      <div class="m-eyebrow mb-1.5">{{ t('chain.node.liveTitle') }}</div>
      <div v-if="!live" class="text-ink-3">{{ t('chain.node.noLive') }}</div>
      <dl v-else class="m-kv">
        <dt>{{ t('common.status') }}</dt>
        <dd :class="live.active ? 'text-ok' : 'text-ink-3'">{{ live.active ? t('chain.edge.active') : t('chain.edge.inactive') }}</dd>
        <dt>{{ t('chain.edge.latency') }}</dt>
        <dd class="num">{{ formatLatency(live.latency_ms) }}</dd>
        <template v-if="live.loss_pct !== null && live.loss_pct !== undefined">
          <dt>{{ t('chain.edge.loss') }}</dt>
          <dd class="num">{{ formatPercent(live.loss_pct) }}</dd>
        </template>
        <dt>{{ t('chain.edge.availability') }}</dt>
        <dd class="num">
          <template v-if="live.availability === null || live.availability === undefined">—</template>
          <template v-else>
            {{ formatPercent(live.availability * 100) }}
            <span v-if="live.reported_targets" class="text-ink-3">({{ live.healthy_targets ?? 0 }}/{{ live.reported_targets }})</span>
          </template>
        </dd>
      </dl>
    </div>
  </div>
</template>
