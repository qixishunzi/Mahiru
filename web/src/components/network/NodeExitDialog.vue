<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NCheckbox, NInput, NRadio, NRadioGroup, NSelect, NTabPane, NTabs } from 'naive-ui'
import type { Node, Outbound } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { networkApi } from '@/api/network'
import { isApiError } from '@/api/client'
import { feedback } from '@/services/feedback'
import { errorMessage } from '@/utils/labels'
import AppDialog from '@/components/common/AppDialog.vue'
import { countryFlag } from './display'

// 落地 / 路由出站 for one node. "整个节点": every user of the node leaves
// through one exit. "子节点": routed sub-nodes on the node's inbound, one per
// exit; only users given a sub-node (through their plan) leave through it.
// An exit is a landing node on another server (the landing link is created
// for you), an outbound of this server (WARP, proxies…) or a load balancer.
const props = defineProps<{ show: boolean; node: Node | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [] }>()
const { t } = useI18n()

const scope = ref<'node' | 'sub'>('sub')
const tab = ref<'landing' | 'outbound' | 'balancer'>('landing')
const nodes = ref<Node[]>([])
const outbounds = ref<Outbound[]>([])
const picked = ref<string[]>([])
const outboundId = ref<string | null>(null)
const balancerId = ref<string | null>(null)
const name = ref('')
const search = ref('')
const busy = ref(false)
const error = ref('')

watch(
  () => props.show,
  async (s) => {
    if (!s || !props.node) return
    scope.value = 'sub'
    tab.value = 'landing'
    picked.value = []
    outboundId.value = balancerId.value = null
    name.value = search.value = error.value = ''
    try {
      const [ns, os] = await Promise.all([
        resourceApi.list<Node>('nodes', { page_size: 500 }),
        resourceApi.list<Outbound>('outbounds', { page_size: 500 }),
      ])
      nodes.value = ns.items
      outbounds.value = os.items
    } catch (e) {
      error.value = errorMessage(e)
    }
  },
  { immediate: true },
)

const serverId = computed(() => props.node?.server_id ?? null)
// landing nodes: real inbounds on another managed server
const landingNodes = computed(() =>
  nodes.value.filter(
    (n) =>
      n.inbound_id &&
      n.server_id &&
      n.server_id !== serverId.value &&
      !n.parent_node_id &&
      (!search.value.trim() || n.name.toLowerCase().includes(search.value.trim().toLowerCase())),
  ),
)
const here = (o: Outbound) => !o.server_id || o.server_id === serverId.value
const outboundOptions = computed(() =>
  outbounds.value
    .filter((o) => here(o) && o.enabled && !['direct', 'block', 'dns', 'group', 'landing', 'node'].includes(o.kind))
    .map((o) => ({ label: o.name, value: o.id })),
)
const balancerOptions = computed(() =>
  outbounds.value.filter((o) => here(o) && o.enabled && o.kind === 'group').map((o) => ({ label: o.name, value: o.id })),
)

function toggle(id: string, on: boolean) {
  if (scope.value === 'node') {
    picked.value = on ? [id] : []
    return
  }
  picked.value = on ? [...picked.value, id] : picked.value.filter((x) => x !== id)
}
watch(scope, (s) => {
  if (s === 'node' && picked.value.length > 1) picked.value = picked.value.slice(0, 1)
})

const target = computed(() => {
  if (tab.value === 'landing') return picked.value.length ? { landing_node_ids: picked.value } : null
  const id = tab.value === 'outbound' ? outboundId.value : balancerId.value
  return id ? { outbound_id: id } : null
})
const count = computed(() => (tab.value === 'landing' ? picked.value.length : target.value ? 1 : 0))

async function submit(clear = false) {
  if (!props.node) return
  busy.value = true
  error.value = ''
  try {
    const body = clear
      ? { scope: 'node' as const, clear: true }
      : { scope: scope.value, ...(target.value ?? {}), name: scope.value === 'sub' && count.value === 1 ? name.value.trim() : '' }
    await networkApi.nodeExits(props.node.id, body)
    feedback.success(clear ? t('nodeExit.cleared') : scope.value === 'sub' ? t('nodeExit.created', { n: count.value }) : t('nodeExit.set'))
    emit('saved')
    emit('update:show', false)
  } catch (e) {
    error.value = isApiError(e) ? (Object.values(e.fieldErrors())[0] ?? errorMessage(e)) : errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AppDialog :show="show" :width="620" fixed-height :title="t('nodeExit.title', { name: node?.name ?? '' })" @update:show="emit('update:show', $event)">
    <NRadioGroup v-model:value="scope" class="mb-1 flex flex-col gap-1.5">
      <NRadio value="sub">
        <span class="font-medium">{{ t('nodeExit.scopeSub') }}</span>
      </NRadio>
      <NRadio value="node">
        <span class="font-medium">{{ t('nodeExit.scopeNode') }}</span>
      </NRadio>
    </NRadioGroup>
    <div v-if="scope === 'node' && node?.exit_name" class="mb-1 text-[12.5px] text-ink-2">
      {{ t('nodeExit.current', { name: node.exit_name }) }}
    </div>

    <NTabs v-model:value="tab" type="line" size="small" class="mt-2">
      <NTabPane name="landing" :tab="t('nodeExit.tabLanding')">
        <NInput v-model:value="search" size="small" clearable :placeholder="t('nodeExit.search')" class="mb-2" />
        <ul class="m-0 max-h-[300px] list-none overflow-y-auto rounded-md border border-line p-0">
          <li v-for="n in landingNodes" :key="n.id" class="border-b border-line last:border-b-0">
            <label class="flex cursor-pointer items-center gap-2.5 px-3 py-2 hover:bg-surface-2">
              <NCheckbox :checked="picked.includes(n.id)" @update:checked="(v: boolean) => toggle(n.id, v)" />
              <span class="flex-none">{{ countryFlag(n.country_code) }}</span>
              <span class="min-w-0 flex-1 truncate text-[13px]">{{ n.name }}</span>
              <span v-if="picked.includes(n.id) && scope === 'sub'" class="num text-[11.5px] text-ink-3">#{{ picked.indexOf(n.id) + 1 }}</span>
            </label>
          </li>
          <li v-if="!landingNodes.length" class="px-3 py-6 text-center text-[12.5px] text-ink-3">{{ t('nodeExit.noLanding') }}</li>
        </ul>
      </NTabPane>
      <NTabPane name="outbound" :tab="t('nodeExit.tabOutbound')">
        <NSelect v-model:value="outboundId" :options="outboundOptions" filterable clearable :placeholder="t('nodeExit.pickOutbound')" />
      </NTabPane>
      <NTabPane name="balancer" :tab="t('nodeExit.tabBalancer')">
        <NSelect v-model:value="balancerId" :options="balancerOptions" clearable :placeholder="t('nodeExit.pickBalancer')" />
      </NTabPane>
    </NTabs>

    <div v-if="scope === 'sub' && count === 1" class="mt-3">
      <div class="mb-1 text-[12.5px] text-ink-2">{{ t('nodeExit.subName') }}</div>
      <NInput v-model:value="name" size="small" :placeholder="t('nodeExit.subNameAuto')" />
    </div>
    <NAlert v-if="error" type="error" :show-icon="false" class="mt-3">{{ error }}</NAlert>

    <template #footer>
      <div class="flex w-full items-center gap-2">
        <NButton v-if="scope === 'node' && node?.exit_name" quaternary :loading="busy" @click="submit(true)">{{ t('nodeExit.clear') }}</NButton>
        <span class="flex-1" />
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="busy" :disabled="!count" @click="submit()">
          {{ scope === 'sub' ? (count > 1 ? t('nodeExit.createSubs', { n: count }) : t('nodeExit.createSub')) : t('nodeExit.setNode') }}
        </NButton>
      </div>
    </template>
  </AppDialog>
</template>
