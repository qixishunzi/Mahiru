<script setup lang="ts">
import { protocolName } from './display'
import { computed, shallowRef, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTag } from 'naive-ui'
import type { Node } from '@/api/types'
import { networkApi, type NodeRelationsView, type RefSummary } from '@/api/network'
import { enumLabel } from '@/utils/labels'
import { formatNumber } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'

// Everything a node is connected to (GET /nodes/{id}/relations): its server,
// inbound, outbound, chain, parent and child nodes, groups, plans and usage.

const props = defineProps<{ node: Node | null }>()
const { t } = useI18n()

const data = shallowRef<NodeRelationsView | null>(null)
const error = shallowRef<unknown>(null)
const loading = ref(false)

async function load() {
  if (!props.node) return
  loading.value = true
  error.value = null
  try {
    data.value = await networkApi.nodeRelations(props.node.id)
  } catch (e) {
    data.value = null
    error.value = e
  } finally {
    loading.value = false
  }
}

watch(
  () => props.node?.id,
  () => void load(),
  { immediate: true },
)

const lists = computed(() => {
  const d = data.value
  if (!d) return []
  const rows: { key: string; resource: string; items: RefSummary[] }[] = [
    { key: 'children', resource: 'nodes', items: d.children ?? [] },
    { key: 'groups', resource: 'node-groups', items: d.groups ?? [] },
    { key: 'plans', resource: 'plans', items: d.plans ?? [] },
  ]
  return rows
})
</script>

<template>
      <AsyncState
        :loading="loading"
        :error="error"
        :path="`/api/v1/admin/nodes/${node?.id ?? '{id}'}/relations`"
        compact
        @retry="load"
      >
        <div v-if="data" class="flex flex-col gap-5">
          <dl class="m-kv">
            <dt>{{ t('fields.server_id') }}</dt>
            <dd class="flex items-center gap-2">
              <RefLink v-if="data.server" :id="data.server.id" resource="servers" :label="data.server.name" />
              <span v-else class="text-ink-3">—</span>
              <StatusTag v-if="data.server?.status" :value="data.server.status" />
            </dd>
            <dt>{{ t('fields.inbound_id') }}</dt>
            <dd>
              <template v-if="data.inbound">
                <RefLink :id="data.inbound.id" resource="inbounds" :label="data.inbound.name" />
                <span class="ml-1.5 text-[12px] text-ink-3">{{ protocolName(data.inbound.protocol) }} · {{ data.inbound.port }}</span>
              </template>
              <span v-else class="text-ink-3">—</span>
            </dd>
            <dt>{{ t('fields.outbound_id') }}</dt>
            <dd>
              <template v-if="data.outbound">
                <RefLink :id="data.outbound.id" resource="outbounds" :label="data.outbound.name" />
                <span class="ml-1.5 text-[12px] text-ink-3">{{ enumLabel(data.outbound.kind) }}</span>
              </template>
              <span v-else class="text-ink-3">—</span>
            </dd>
            <template v-if="data.chain">
              <dt>{{ t('fields.chain_id') }}</dt>
              <dd><RefLink :id="data.chain.id" resource="forward-chains" :label="data.chain.name" /></dd>
            </template>
            <template v-if="data.parent">
              <dt>{{ t('fields.parent_node_id') }}</dt>
              <dd><RefLink :id="data.parent.id" resource="nodes" :label="data.parent.name" /></dd>
            </template>
            <dt>{{ t('node.usersCount') }}</dt>
            <dd class="num">{{ formatNumber(data.users_count ?? 0) }}</dd>
            <template v-if="data.subscriptions_count !== undefined">
              <dt>{{ t('node.subscriptionsCount') }}</dt>
              <dd class="num">{{ formatNumber(data.subscriptions_count) }}</dd>
            </template>
          </dl>
          <div v-for="l in lists" :key="l.key">
            <div class="m-eyebrow mb-1.5">{{ t(`node.rel.${l.key}`) }} · {{ l.items.length }}</div>
            <div v-if="!l.items.length" class="text-[12.5px] text-ink-3">{{ t('common.none') }}</div>
            <ul v-else class="m-0 flex list-none flex-col gap-1 p-0">
              <li v-for="it in l.items" :key="it.id" class="flex items-center justify-between gap-2 text-[13px]">
                <RefLink :id="it.id" :resource="l.resource" :label="it.name" />
                <NTag v-if="it.type" size="tiny" :bordered="false">{{ enumLabel(it.type) }}</NTag>
              </li>
            </ul>
          </div>
        </div>
      </AsyncState>
</template>
