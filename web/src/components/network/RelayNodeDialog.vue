<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NCheckbox, NFormItem, NInput, NInputNumber, NRadioButton, NRadioGroup, NSelect, NSpin, NSwitch } from 'naive-ui'
import { ArrowRight, CircleCheck } from '@lucide/vue'
import type { Node, Server } from '@/api/types'
import { isApiError } from '@/api/client'
import { networkApi } from '@/api/network'
import { resourceApi } from '@/api/resources'
import { errorMessage } from '@/utils/labels'
import AppDialog from '@/components/common/AppDialog.vue'
import CopyText from '@/components/common/CopyText.vue'
import RefSelect from '@/components/resource/RefSelect.vue'

// Relay: users connect to a relay server, which forwards (through further
// relay servers, in order) to the last hop. The last hop is a landing node —
// users authenticate on its inbound and a relay node is created — or a typed
// address, which only forwards: clients keep the target's own settings and use
// the entry address. The panel builds and deploys a forward chain.
const props = defineProps<{ show: boolean; landingId?: string | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [] }>()
const { t } = useI18n()

type Target = 'node' | 'address'
const target = ref<Target>('node')
const landing = ref<string | null>(null)
const landingRow = shallowRef<Node | null>(null)
const targetAddress = ref('')
const targetPort = ref<number | null>(null)
const protocol = ref<'tcp' | 'udp' | 'both'>('tcp')
const servers = shallowRef<Server[]>([])
const hops = ref<string[]>([])
const port = ref<number | null>(null)
const name = ref('')
const errors = ref<Record<string, string>>({})
const saving = ref(false)
const error = ref('')

// after submit: the chain deploys; for a landing node its node then appears
const chainId = ref('')
const viaTunnel = ref(false)
const tunnelInfo = ref<{ name: string; udp_port: number } | null>(null)
const entry = ref('')
const node = shallowRef<Node | null>(null)
const active = ref(false)
const failed = ref('')
let timer: ReturnType<typeof setTimeout> | null = null
let deadline = 0

const byNode = computed(() => target.value === 'node')
const serverName = (id: string) => servers.value.find((s) => s.id === id)?.name ?? id
const serverOptions = computed(() =>
  servers.value
    .filter((s) => !byNode.value || s.id !== landingRow.value?.server_id)
    .map((s) => ({ label: [s.name, s.region].filter(Boolean).join(' · '), value: s.id })),
)
const addressLabel = computed(() => {
  const a = targetAddress.value.trim()
  if (!a) return ''
  const host = a.includes(':') && !a.startsWith('[') ? `[${a}]` : a
  return targetPort.value ? `${host}:${targetPort.value}` : host
})
const targetLabel = computed(() => (byNode.value ? (landingRow.value?.name ?? '') : addressLabel.value))
const suggested = computed(() => (hops.value.length && targetLabel.value ? `${serverName(hops.value[0]!)} → ${targetLabel.value}` : ''))
const path = computed(() => [...hops.value.map(serverName), targetLabel.value || '?'])

function stop() {
  if (timer) clearTimeout(timer)
  timer = null
}
onBeforeUnmount(stop)

async function start() {
  stop()
  target.value = 'node'
  landing.value = props.landingId ?? null
  landingRow.value = null
  targetAddress.value = ''
  targetPort.value = null
  protocol.value = 'tcp'
  hops.value = []
  port.value = null
  name.value = ''
  errors.value = {}
  error.value = ''
  chainId.value = ''
  viaTunnel.value = false
  tunnelInfo.value = null
  entry.value = ''
  node.value = null
  active.value = false
  failed.value = ''
  try {
    servers.value = await resourceApi.all<Server>('servers')
    if (landing.value) landingRow.value = await resourceApi.get<Node>('nodes', landing.value)
  } catch (e) {
    error.value = errorMessage(e)
  }
}
watch(
  () => props.show,
  (s) => {
    if (s) void start()
    else stop()
  },
  { immediate: true },
)

function onLanding(row: Node | null) {
  landing.value = row?.id ?? null
  landingRow.value = row
  hops.value = hops.value.filter((h) => h !== row?.server_id)
}

// nodes on the same inbound (parent, routed sub-nodes) share its IP and port:
// one entry serves them all, each keeping its own credentials and exit
const related = ref<{ id: string; name: string }[]>([])
const relatedPicked = ref<string[]>([])
watch(landing, async (id) => {
  related.value = []
  relatedPicked.value = []
  if (!id) return
  try {
    related.value = (await networkApi.relatedNodes(id)) ?? []
    relatedPicked.value = related.value.map((r) => r.id)
  } catch {
    // no related nodes offered
  }
})
function toggleRelated(id: string, on: boolean) {
  relatedPicked.value = on ? [...relatedPicked.value, id] : relatedPicked.value.filter((x) => x !== id)
}

async function poll() {
  try {
    const [r, ch] = await Promise.all([
      byNode.value ? resourceApi.list<Node>('nodes', { chain_id: chainId.value, page_size: 5 }) : Promise.resolve(null),
      resourceApi.get<{ status: string; last_error: string }>('forward-chains', chainId.value),
    ])
    if (r?.items[0]) {
      node.value = r.items[0]
      emit('created')
      return
    }
    if (!byNode.value && ch.status === 'active') {
      active.value = true
      return
    }
    if (ch.status === 'partial_failed' || ch.status === 'error' || ch.status === 'rolling_back') {
      failed.value = ch.last_error || ch.status
      return
    }
  } catch {
    // keep waiting; a transient error is not a failed deployment
  }
  if (Date.now() < deadline) timer = setTimeout(poll, 2000)
  else failed.value = t('relay.deployTimeout')
}

async function submit() {
  const e: Record<string, string> = {}
  if (byNode.value && !landing.value) e.target_node_id = t('common.required')
  if (!byNode.value && !targetAddress.value.trim()) e.target_address = t('common.required')
  if (!byNode.value && !targetPort.value) e.target_port = t('common.required')
  if (!hops.value.length) e.server_ids = t('common.required')
  errors.value = e
  if (Object.keys(e).length) return
  saving.value = true
  error.value = ''
  try {
    const r = await networkApi.createRelayNode({
      ...(byNode.value
        ? {
            target_node_id: landing.value!,
            related_node_ids: relatedPicked.value.length ? relatedPicked.value : undefined,
            via_tunnel: viaTunnel.value || undefined,
          }
        : { target_address: targetAddress.value.trim(), target_port: targetPort.value!, protocol: protocol.value }),
      server_ids: hops.value,
      listen_port: port.value ?? 0,
      name: name.value.trim() || undefined,
    })
    chainId.value = r.chain_id
    tunnelInfo.value = r.tunnel ?? null
    entry.value = r.entry
    if (r.node) {
      node.value = r.node
      emit('created')
    } else {
      deadline = Date.now() + 90_000
      timer = setTimeout(poll, 1500)
    }
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    else error.value = errorMessage(err)
  } finally {
    saving.value = false
  }
}

const doneAddress = computed(() => (node.value ? `${node.value.host}:${node.value.port}` : entry.value))
const done = computed(() => !!node.value || active.value)
const err = (k: string) => errors.value[k]
</script>

<template>
  <AppDialog :show="show" :title="t('relay.title')" :width="600" @update:show="emit('update:show', $event)">
    <!-- submitted -->
    <div v-if="chainId" class="flex min-h-[320px] flex-col items-center justify-center gap-3 text-center">
      <template v-if="done">
        <CircleCheck :size="40" class="text-ok" />
        <div class="text-[16px] font-medium text-ink">
          {{ node ? t('relay.done', { name: node.name }) : t('relay.doneForward', { target: targetLabel }) }}
        </div>
        <div class="flex items-center gap-2 text-[13px] text-ink-2">
          <span>{{ t('relay.address') }}</span>
          <CopyText v-if="doneAddress" :text="doneAddress" />
        </div>
        <p v-if="!node" class="m-0 max-w-[440px] text-[12.5px] text-ink-3">{{ t('relay.forwardUse') }}</p>
        <NAlert v-if="tunnelInfo" type="warning" :show-icon="false" class="w-full text-left text-[12.5px]">
          {{ t('relay.tunnelPort', { port: tunnelInfo.udp_port }) }}
        </NAlert>
      </template>
      <NAlert v-else-if="failed" type="error" :show-icon="false" class="w-full text-left">{{ t('relay.failed', { error: failed }) }}</NAlert>
      <template v-else>
        <NSpin size="medium" />
        <div class="text-[14px] text-ink">{{ byNode ? t('relay.deploying') : t('relay.deployingForward') }}</div>
        <div class="text-[12.5px] text-ink-3">{{ path.join(' → ') }}</div>
      </template>
    </div>

    <!-- form -->
    <div v-else class="flex min-h-[320px] flex-col">
      <NFormItem :label="t('relay.lastHop')" :show-feedback="false" class="mb-4">
        <NRadioGroup v-model:value="target">
          <NRadioButton value="node">{{ t('relay.byNode') }}</NRadioButton>
          <NRadioButton value="address">{{ t('relay.byAddress') }}</NRadioButton>
        </NRadioGroup>
      </NFormItem>

      <NFormItem
        v-if="byNode"
        :label="t('relay.landing')"
        required
        :validation-status="err('target_node_id') ? 'error' : undefined"
        :feedback="err('target_node_id')"
      >
        <RefSelect
          resource="nodes"
          :model-value="landing"
          :filters="{ type: 'direct' }"
          :clearable="false"
          @pick="(row) => onLanding(row as unknown as Node | null)"
        />
      </NFormItem>
      <label v-if="byNode" class="mb-4 flex items-start justify-between gap-3 rounded-md border border-line px-3 py-2.5">
        <span>
          <span class="block text-[13px] font-medium">{{ t('relay.viaTunnel') }}</span>
        </span>
        <NSwitch v-model:value="viaTunnel" />
      </label>
      <div v-if="byNode && related.length" class="mb-4 rounded-md border border-line px-3 py-2.5">
        <div class="mb-1.5 text-[12.5px] text-ink-2">{{ t('relay.related', { n: related.length }) }}</div>
        <div class="flex flex-col gap-1">
          <NCheckbox
            v-for="r in related"
            :key="r.id"
            :checked="relatedPicked.includes(r.id)"
            @update:checked="(v: boolean) => toggleRelated(r.id, v)"
          >
            <span class="text-[13px]">{{ r.name }}</span>
          </NCheckbox>
        </div>
      </div>
      <template v-else>
        <div class="grid grid-cols-[1fr_120px] gap-x-3">
          <NFormItem
            :label="t('relay.targetAddress')"
            required
            :validation-status="err('target_address') ? 'error' : undefined"
            :feedback="err('target_address')"
          >
            <NInput v-model:value="targetAddress" class="mono" placeholder="203.0.113.7 / example.com" />
          </NFormItem>
          <NFormItem
            :label="t('fields.port')"
            required
            :validation-status="err('target_port') ? 'error' : undefined"
            :feedback="err('target_port')"
          >
            <NInputNumber v-model:value="targetPort" :min="1" :max="65535" class="w-full" />
          </NFormItem>
        </div>
        <NFormItem :label="t('relay.protocol')" :validation-status="err('protocol') ? 'error' : undefined" :feedback="err('protocol')">
          <NRadioGroup v-model:value="protocol">
            <NRadioButton value="tcp">TCP</NRadioButton>
            <NRadioButton value="udp">UDP</NRadioButton>
            <NRadioButton value="both">TCP + UDP</NRadioButton>
          </NRadioGroup>
        </NFormItem>
      </template>

      <NFormItem :label="t('relay.servers')" required :validation-status="err('server_ids') ? 'error' : undefined" :feedback="err('server_ids')">
        <NSelect v-model:value="hops" multiple filterable :options="serverOptions" :max-tag-count="5" />
      </NFormItem>
      <div v-if="hops.length && targetLabel" class="-mt-2 mb-4 flex flex-wrap items-center gap-1.5 text-[12.5px]">
        <template v-for="(p, i) in path" :key="i">
          <span class="rounded border border-line px-1.5 py-0.5" :class="i === path.length - 1 ? 'border-brand text-brand' : 'text-ink-2'">{{ p }}</span>
          <ArrowRight v-if="i < path.length - 1" :size="13" class="text-ink-3" />
        </template>
      </div>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :label="t('relay.port')" :validation-status="err('listen_port') ? 'error' : undefined" :feedback="err('listen_port')">
          <NInputNumber v-model:value="port" :min="1" :max="65535" clearable :placeholder="t('relay.portAuto')" class="w-full" />
        </NFormItem>
        <NFormItem :label="t('fields.name')" :validation-status="err('name') ? 'error' : undefined" :feedback="err('name')">
          <NInput v-model:value="name" :maxlength="128" :placeholder="suggested" />
        </NFormItem>
      </div>
      <NAlert v-if="error" type="error" :show-icon="false">{{ error }}</NAlert>
    </div>

    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton v-if="chainId" type="primary" @click="emit('update:show', false)">{{ t('common.done') }}</NButton>
        <NButton v-else type="primary" :loading="saving" @click="submit">{{ t('relay.create') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
