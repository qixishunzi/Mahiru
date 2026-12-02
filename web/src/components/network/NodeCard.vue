<script setup lang="ts">
import { computed } from 'vue'
import { NTag } from 'naive-ui'
import type { Node } from '@/api/types'
import { formatLatency } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import StatusTag from '@/components/common/StatusTag.vue'
import RefLink from '@/components/common/RefLink.vue'
import { countryFlag, protocolDetail, protocolName } from './display'

// One node in the card view (the default on phones): name, protocol, the
// address clients dial and server.
const props = defineProps<{ node: Node }>()
defineEmits<{ open: [] }>()
const n = computed(() => props.node)
const flag = computed(() => countryFlag(n.value.country_code))
const detail = computed(() => protocolDetail(n.value.protocol, n.value.transport, n.value.security))
</script>

<template>
  <div class="m-panel flex w-full flex-col gap-2.5 p-4 text-left">
    <div class="flex items-start justify-between gap-2">
      <button type="button" class="m-link min-w-0 truncate text-left text-[14px] font-medium" @click="$emit('open')">
        <span v-if="flag" class="mr-1">{{ flag }}</span>{{ n.name }}
      </button>
      <StatusTag v-if="n.maintenance" value="maintenance" />
    </div>
    <div class="flex flex-wrap items-center gap-1.5 text-[12px]">
      <NTag v-if="n.protocol" size="small" :bordered="false">{{ protocolName(n.protocol) }}</NTag>
      <span v-if="detail" class="text-ink-3">{{ detail }}</span>
      <span v-if="!n.inbound_id" class="text-ink-3">{{ enumLabel(n.type) }}</span>
      <span v-if="n.latency_ms > 0" class="num ml-auto text-ink-3">{{ formatLatency(n.latency_ms) }}</span>
    </div>
    <div class="mono truncate text-[12px] text-ink-2">{{ n.connect || '—' }}</div>
    <div v-if="n.server_id" class="text-[12px] text-ink-3">
      <RefLink :id="n.server_id" resource="servers" class="truncate" />
    </div>
  </div>
</template>
