<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NFormItem, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import { Layers, Server, Trash2, X } from '@lucide/vue'
import type { ChainExit, ChainIssue, ChainMember, ChainNode, ChainNodeKind } from '@/api/types'
import type { ChainHopLive } from '@/api/chains'
import { enumLabel } from '@/utils/labels'
import { formatPercent, formatRate } from '@/utils/format'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import UnitInput from '@/components/resource/UnitInput.vue'
import ChainIssueList from './ChainIssueList.vue'
import { ENGINES, EXIT_TYPES, KINDS, hasMember } from './chainModel'

const props = defineProps<{ node: ChainNode; issues: ChainIssue[]; live: ChainHopLive[]; liveOn: boolean; readonly: boolean }>()
const emit = defineEmits<{ update: [patch: Partial<ChainNode>, coalesce?: string]; kind: [ChainNodeKind]; remove: [] }>()
const { t } = useI18n()

const members = computed(() => props.node.members ?? [])
const exit = computed<ChainExit>(() => props.node.exit ?? { type: 'node' })
const key = (f: string) => `node:${props.node.id}:${f}`

function setMember(i: number, patch: Partial<ChainMember>, field: string) {
  const next = members.value.map((m, j) => (j === i ? { ...m, ...patch } : m))
  emit('update', { members: next }, key(`member:${i}:${field}`))
}

function removeMember(i: number) {
  emit('update', { members: members.value.filter((_, j) => j !== i) })
}

function addMember(m: ChainMember) {
  if (hasMember(props.node, m)) return
  emit('update', { members: [...members.value, { weight: 1, ...m }] })
}

function setExit(patch: Partial<ChainExit>, field?: string) {
  emit('update', { exit: { ...exit.value, ...patch } }, field ? key(`exit:${field}`) : undefined)
}

function setExitType(type: string) {
  emit('update', { exit: { type } })
}

const kindOptions = computed(() => KINDS.map((k) => ({ label: enumLabel(k), value: k })))
const engineOptions = computed(() => ENGINES.map((e) => ({ label: enumLabel(e), value: e })))
const exitTypeOptions = computed(() => EXIT_TYPES.map((x) => ({ label: t(`chain.node.exitTypes.${x}`), value: x })))

function memPct(h: ChainHopLive): number | null {
  return h.mem_used && h.mem_total ? (h.mem_used / h.mem_total) * 100 : null
}
</script>

<template>
  <div class="flex flex-col gap-1">
    <div class="flex items-center justify-between gap-2">
      <div class="m-eyebrow">
        {{ enumLabel(node.kind) }} · <span class="mono normal-case">{{ node.id }}</span>
      </div>
      <NButton v-if="!readonly" size="tiny" quaternary type="error" @click="emit('remove')">
        <template #icon><Trash2 :size="13" /></template>
        {{ t('chain.node.deleteNode') }}
      </NButton>
    </div>

    <ChainIssueList v-if="issues.length" :issues="issues" compact class="mb-2" />

    <NFormItem :label="t('chain.node.kind')" :show-feedback="false" class="mb-3">
      <NSelect
        :value="node.kind"
        :options="kindOptions"
        :disabled="readonly"
        size="small"
        @update:value="(k: ChainNodeKind) => emit('kind', k)"
      />
    </NFormItem>
    <NFormItem :label="t('chain.node.label')" :show-feedback="false" class="mb-3">
      <NInput
        :value="node.label ?? ''"
        size="small"
        :disabled="readonly"
        :placeholder="t('chain.node.labelPlaceholder')"
        @update:value="(v: string) => emit('update', { label: v }, key('label'))"
      />
    </NFormItem>

    <template v-if="node.kind !== 'exit'">
      <div class="mb-1 mt-1 flex items-center justify-between">
        <span class="text-[13px] font-medium">{{ t('chain.node.members') }}</span>
        <span class="text-[12px] text-ink-3">{{ t('chain.node.memberCount', { n: members.length }) }}</span>
      </div>
      <div v-if="!members.length" class="mb-2 rounded-md border border-dashed border-line px-3 py-2 text-[12px] text-ink-3">
        {{ t('chain.node.noMembers') }}
      </div>
      <div v-for="(m, i) in members" :key="i" class="mb-2 rounded-md border border-line p-2">
        <div class="mb-1.5 flex items-center gap-1.5 text-[12.5px]">
          <Layers v-if="m.server_group_id" :size="13" class="flex-none text-ink-3" />
          <Server v-else :size="13" class="flex-none text-ink-3" />
          <span class="min-w-0 flex-1 truncate">
            <RefLink v-if="m.server_group_id" :id="m.server_group_id" resource="server-groups" />
            <RefLink v-else :id="m.server_id" resource="servers" />
          </span>
          <button
            v-if="!readonly"
            type="button"
            class="flex h-5 w-5 items-center justify-center rounded text-ink-3 hover:bg-surface-2 hover:text-bad"
            :aria-label="t('common.remove')"
            @click="removeMember(i)"
          >
            <X :size="13" />
          </button>
        </div>
        <div class="grid grid-cols-2 gap-1.5">
          <NInputNumber
            :value="m.weight ?? 1"
            size="small"
            :min="0"
            :max="100"
            :disabled="readonly"
            :placeholder="t('chain.node.weight')"
            @update:value="(v: number | null) => setMember(i, { weight: v ?? 1 }, 'weight')"
          >
            <template #prefix
              ><span class="text-[11px] text-ink-3">{{ t('chain.node.weight') }}</span></template
            >
          </NInputNumber>
          <label class="flex items-center justify-end gap-1.5 text-[12px] text-ink-2">
            {{ t('chain.node.backup') }}
            <NSwitch
              size="small"
              :value="!!m.backup"
              :disabled="readonly"
              @update:value="(v: boolean) => setMember(i, { backup: v }, 'backup')"
            />
          </label>
          <NInput
            v-if="m.server_id"
            class="col-span-2"
            size="small"
            :value="m.address ?? ''"
            :disabled="readonly"
            :placeholder="t('chain.node.addressPlaceholder')"
            @update:value="(v: string) => setMember(i, { address: v || undefined }, 'address')"
          />
          <NInput
            v-if="m.server_id"
            class="col-span-2"
            size="small"
            :value="m.interface ?? ''"
            :disabled="readonly"
            :placeholder="t('chain.node.interface')"
            @update:value="(v: string) => setMember(i, { interface: v || undefined }, 'interface')"
          />
        </div>
      </div>
      <div v-if="!readonly" class="mb-3 grid grid-cols-1 gap-1.5">
        <RefSelect
          resource="servers"
          :model-value="null"
          size="small"
          :placeholder="t('chain.node.addServer')"
          @update:model-value="(v) => typeof v === 'string' && v && addMember({ server_id: v })"
        />
        <RefSelect
          resource="server-groups"
          :model-value="null"
          size="small"
          :placeholder="t('chain.node.addGroup')"
          @update:model-value="(v) => typeof v === 'string' && v && addMember({ server_group_id: v })"
        />
      </div>

      <NFormItem class="mb-1">
        <template #label><FieldLabel :text="t('chain.node.listenPort')" :help="t('chain.node.listenPortHint')" /></template>
        <NInputNumber
          :value="node.listen_port ?? 0"
          size="small"
          :min="0"
          :max="65535"
          :disabled="readonly"
          class="w-full"
          @update:value="(v: number | null) => emit('update', { listen_port: v ?? 0 }, key('listen_port'))"
        />
      </NFormItem>
      <NFormItem class="mb-1">
        <template #label
          ><FieldLabel :text="t('chain.node.engine')" :help="node.engine === 'nftables' ? t('chain.node.engineHint') : undefined"
        /></template>
        <NSelect
          :value="node.engine || 'userspace'"
          size="small"
          :options="engineOptions"
          :disabled="readonly"
          @update:value="(v: string) => emit('update', { engine: v })"
        />
      </NFormItem>
      <NFormItem :label="t('chain.node.speedLimit')" :show-feedback="false" class="mb-3">
        <UnitInput
          kind="rate"
          size="small"
          zero-unlimited
          :model-value="node.speed_limit_bps ?? 0"
          :disabled="readonly"
          :placeholder="t('common.unlimited')"
          @update:model-value="(v) => emit('update', { speed_limit_bps: v ?? 0 }, key('speed'))"
        />
      </NFormItem>
      <NFormItem :label="t('chain.node.quota')" :show-feedback="false" class="mb-3">
        <UnitInput
          kind="bytes"
          size="small"
          zero-unlimited
          :model-value="node.quota_bytes ?? 0"
          :disabled="readonly"
          :placeholder="t('common.unlimited')"
          @update:model-value="(v) => emit('update', { quota_bytes: v ?? 0 }, key('quota'))"
        />
      </NFormItem>
      <NFormItem :label="t('chain.node.connLimit')" :show-feedback="false" class="mb-3">
        <NInputNumber
          :value="node.conn_limit ? node.conn_limit : null"
          size="small"
          :min="0"
          clearable
          :disabled="readonly"
          class="w-full"
          :placeholder="t('common.unlimited')"
          @update:value="(v: number | null) => emit('update', { conn_limit: v ?? 0 }, key('conn_limit'))"
        />
      </NFormItem>
    </template>

    <template v-else>
      <NFormItem :label="t('chain.node.exitType')" :show-feedback="false" class="mb-3">
        <NSelect :value="exit.type" size="small" :options="exitTypeOptions" :disabled="readonly" @update:value="setExitType" />
      </NFormItem>
      <NFormItem :label="t('chain.node.exitTarget')" :show-feedback="false" class="mb-3">
        <RefSelect
          v-if="exit.type === 'node'"
          resource="nodes"
          size="small"
          :model-value="exit.node_id ?? null"
          :disabled="readonly"
          @update:model-value="(v) => setExit({ node_id: (v as string | null) ?? undefined })"
        />
        <RefSelect
          v-else-if="exit.type === 'inbound'"
          resource="inbounds"
          size="small"
          :model-value="exit.inbound_id ?? null"
          :disabled="readonly"
          @update:model-value="(v) => setExit({ inbound_id: (v as string | null) ?? undefined })"
        />
        <RefSelect
          v-else-if="exit.type === 'external_node'"
          resource="external-nodes"
          size="small"
          :model-value="exit.external_node_id ?? null"
          :disabled="readonly"
          @update:model-value="(v) => setExit({ external_node_id: (v as string | null) ?? undefined })"
        />
        <div v-else class="grid w-full grid-cols-[1fr_96px] gap-1.5">
          <NInput
            :value="exit.address ?? ''"
            size="small"
            :disabled="readonly"
            :placeholder="t('chain.node.targetAddress')"
            @update:value="(v: string) => setExit({ address: v.trim() }, 'address')"
          />
          <NInputNumber
            :value="exit.port ?? null"
            size="small"
            :min="1"
            :max="65535"
            :disabled="readonly"
            :placeholder="t('chain.node.targetPort')"
            @update:value="(v: number | null) => setExit({ port: v ?? undefined }, 'port')"
          />
        </div>
      </NFormItem>
    </template>

    <div v-if="liveOn" class="mt-1 rounded-md border border-line bg-surface-2 p-2.5">
      <div class="m-eyebrow mb-1.5">{{ t('chain.node.liveTitle') }}</div>
      <div v-if="!live.length" class="text-[12px] text-ink-3">{{ t('chain.node.noLive') }}</div>
      <div v-for="h in live" :key="h.rule_id ?? h.server_id" class="mb-1.5 text-[12px] last:mb-0">
        <div class="flex items-center justify-between gap-2">
          <RefLink :id="h.server_id" resource="servers" :label="h.server_name" />
          <StatusTag v-if="h.server_status" :value="h.server_status" />
        </div>
        <div class="num mt-0.5 flex flex-wrap gap-x-3 text-ink-3">
          <span v-if="h.listen_port">:{{ h.listen_port }}</span>
          <span v-if="h.cpu !== undefined && h.cpu !== null">{{ t('chain.node.cpu') }} {{ formatPercent(h.cpu) }}</span>
          <span v-if="memPct(h) !== null">{{ t('chain.node.mem') }} {{ formatPercent(memPct(h)) }}</span>
          <span v-if="h.rate_up !== undefined">↑ {{ formatRate(h.rate_up) }}</span>
          <span v-if="h.rate_down !== undefined">↓ {{ formatRate(h.rate_down) }}</span>
          <span v-if="h.conns !== undefined">{{ t('chain.node.conns') }} {{ h.conns }}</span>
          <span v-if="h.healthy !== undefined" :class="h.healthy ? 'text-ok' : 'text-bad'">
            {{ h.healthy ? t('chain.node.healthy') : t('chain.node.unhealthy') }}
          </span>
        </div>
      </div>
    </div>
  </div>
</template>
