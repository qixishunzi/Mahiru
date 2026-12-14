<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NFormItem, NInput, NInputNumber, NSelect } from 'naive-ui'
import { CircleCheck, CircleMinus } from '@lucide/vue'
import type { RouteAction } from '@/api/types'
import { routingApi, type SimulateRequest, type SimulateResponse } from '@/api/routing'
import { reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import AppDialog from '@/components/common/AppDialog.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import RefLink from '@/components/common/RefLink.vue'
import RouteActionSummary from './RouteActionSummary.vue'
import { SNIFF_PROTOCOLS } from './routingModel'

const props = defineProps<{ show: boolean; defaultServerId?: string }>()
const emit = defineEmits<{ 'update:show': [boolean]; focus: [policyId: string, ruleId: string] }>()
const { t, te } = useI18n()
const kindLabel = (k: string) => (te(`route.issueKind.${k}`) ? t(`route.issueKind.${k}`) : k)

const input = ref<SimulateRequest>({})
const running = ref(false)
const result = shallowRef<SimulateResponse | null>(null)
const error = ref('')

watch(
  () => [props.show, props.defaultServerId] as const,
  ([s, sid]) => {
    if (s && sid && input.value.server_id !== sid) {
      input.value = { ...input.value, server_id: sid }
      result.value = null
      error.value = ''
    }
  },
  { immediate: true },
)

const networkOptions = computed(() => [
  { label: t('route.any'), value: '' },
  { label: 'TCP', value: 'tcp' },
  { label: 'UDP', value: 'udp' },
])
const protocolOptions = SNIFF_PROTOCOLS.map((p) => ({ label: p, value: p }))

function set<K extends keyof SimulateRequest>(k: K, v: SimulateRequest[K]) {
  input.value = { ...input.value, [k]: v }
}

async function run() {
  error.value = ''
  if (!input.value.server_id && !input.value.node_id) {
    error.value = t('route.simNeedServer')
    return
  }
  const body: SimulateRequest = {}
  for (const [k, v] of Object.entries(input.value) as [keyof SimulateRequest, unknown][]) {
    if (v === null || v === undefined || v === '' || v === 0) continue
    ;(body as Record<string, unknown>)[k] = typeof v === 'string' ? v.trim() : v
  }
  running.value = true
  try {
    result.value = await routingApi.simulate(body)
  } catch (e) {
    result.value = null
    reportError(e)
  } finally {
    running.value = false
  }
}

const actionObj = computed<RouteAction | null>(() => {
  const a = result.value?.action
  return a && typeof a === 'object' ? a : null
})
const actionText = computed(() => {
  const a = result.value?.action
  return typeof a === 'string' ? a : ''
})
</script>

<template>
  <AppDialog
    :show="show"
    :title="t('route.simulate')"
    :width="860"
    @update:show="emit('update:show', $event)"
  >
    <div class="grid grid-cols-1 gap-x-3 sm:grid-cols-2 lg:grid-cols-4">
      <NFormItem :label="t('route.simInput.server')" :show-feedback="false" class="mb-3">
        <RefSelect
          resource="servers"
          :model-value="input.server_id ?? null"
          @update:model-value="(v) => set('server_id', (v as string | null) ?? undefined)"
        />
      </NFormItem>
      <NFormItem :label="t('route.simInput.inbound')" :show-feedback="false" class="mb-3">
        <RefSelect
          resource="inbounds"
          :filters="input.server_id ? { server_id: input.server_id } : undefined"
          :model-value="input.inbound_id ?? null"
          @update:model-value="(v) => set('inbound_id', (v as string | null) ?? undefined)"
        />
      </NFormItem>
      <NFormItem :label="t('route.simInput.node')" :show-feedback="false" class="mb-3">
        <RefSelect
          resource="nodes"
          :model-value="input.node_id ?? null"
          @update:model-value="(v) => set('node_id', (v as string | null) ?? undefined)"
        />
      </NFormItem>
      <NFormItem :label="t('route.simInput.user')" :show-feedback="false" class="mb-3">
        <RefSelect
          resource="users"
          :model-value="input.user_id ?? null"
          @update:model-value="(v) => set('user_id', (v as string | null) ?? undefined)"
        />
      </NFormItem>
      <NFormItem :label="t('route.simInput.domain')" :show-feedback="false" class="mb-3 lg:col-span-2">
        <NInput
          :value="input.domain ?? ''"
          class="mono"
          placeholder="chat.openai.com"
          @update:value="(v: string) => set('domain', v)"
          @keyup.enter="run"
        />
      </NFormItem>
      <NFormItem :label="t('route.simInput.ip')" :show-feedback="false" class="mb-3">
        <NInput :value="input.ip ?? ''" class="mono" placeholder="1.1.1.1" @update:value="(v: string) => set('ip', v)" @keyup.enter="run" />
      </NFormItem>
      <NFormItem :label="t('route.simInput.port')" :show-feedback="false" class="mb-3">
        <NInputNumber
          :value="input.port ?? null"
          :min="1"
          :max="65535"
          @update:value="(v: number | null) => set('port', v ?? undefined)"
        />
      </NFormItem>
      <NFormItem :label="t('route.simInput.network')" :show-feedback="false" class="mb-3">
        <NSelect :value="input.network ?? ''" :options="networkOptions" @update:value="(v: string) => set('network', v || undefined)" />
      </NFormItem>
      <NFormItem :label="t('route.simInput.sourceIp')" :show-feedback="false" class="mb-3">
        <NInput :value="input.source_ip ?? ''" class="mono" placeholder="198.51.100.7" @update:value="(v: string) => set('source_ip', v)" />
      </NFormItem>
      <NFormItem :label="t('route.simInput.protocol')" :show-feedback="false" class="mb-3">
        <NSelect
          :value="input.protocol ?? null"
          :options="protocolOptions"
          clearable
          filterable
          tag
          @update:value="(v: string | null) => set('protocol', v ?? undefined)"
        />
      </NFormItem>
    </div>
    <div class="flex items-center gap-3">
      <NButton type="primary" :loading="running" @click="run">{{ t('route.simulateRun') }}</NButton>
      <span v-if="error" class="text-[12.5px] text-bad">{{ error }}</span>
    </div>

    <div v-if="result" class="mt-5 border-t border-line pt-4">
      <div class="m-eyebrow mb-2">{{ t('route.simResult') }}</div>
      <dl class="m-kv mb-4">
        <dt>{{ t('route.simAction') }}</dt>
        <dd>
          <RouteActionSummary v-if="actionObj" :action="actionObj" />
          <span v-else class="inline-flex flex-wrap items-baseline gap-2">
            <span class="font-medium" :class="actionText === 'block' ? 'text-bad' : 'text-ink'">
              {{ actionText === 'block' ? t('route.action.block') : result.action_name || actionText || '—' }}
            </span>
            <span
              v-if="actionText && actionText !== 'block' && result.action_name && result.action_name !== actionText"
              class="mono text-[12px] text-ink-3"
            >
              {{ actionText }}
            </span>
          </span>
        </dd>
        <dt>{{ t('route.simMatched') }}</dt>
        <dd>
          <template v-if="result.matched">
            <a
              v-if="result.matched.policy_id && result.matched.rule_id"
              href="#"
              class="m-link font-medium"
              @click.prevent="emit('focus', result.matched.policy_id!, result.matched.rule_id!)"
            >
              {{ result.matched.rule_name || result.matched.rule_id }}
            </a>
            <span v-else class="font-medium">{{ result.matched.rule_name }}</span>
            <span v-if="result.matched.policy_id" class="ml-2 text-[12px] text-ink-3">
              <RefLink :id="result.matched.policy_id" resource="routing-policies" />
            </span>
          </template>
          <span v-else class="text-ink-3">{{ t('route.simDefault') }}</span>
        </dd>
      </dl>
      <template v-if="result.issues?.length">
        <div class="m-eyebrow mb-2">{{ t('route.simIssues') }}</div>
        <ul class="m-0 mb-4 flex list-none flex-col gap-1 p-0">
          <li v-for="(iss, k) in result.issues" :key="k" class="rounded-md bg-warn-soft px-2.5 py-1.5 text-[12px]">
            <span class="font-medium">{{ kindLabel(iss.kind) }}</span> · {{ iss.message }}
          </li>
        </ul>
      </template>
      <div class="m-eyebrow mb-2">{{ t('route.simTrace') }}</div>
      <ol class="m-0 flex list-none flex-col gap-1 p-0">
        <li
          v-for="(s, i) in result.trace ?? []"
          :key="i"
          class="flex items-start gap-2 rounded-md px-2 py-1.5 text-[12.5px]"
          :class="s.matched ? 'bg-ok-soft' : ''"
        >
          <span class="num w-6 flex-none text-right text-ink-3">{{ (s.index ?? i) + 1 }}</span>
          <CircleCheck v-if="s.matched" :size="14" class="mt-0.5 flex-none text-ok" />
          <CircleMinus v-else :size="14" class="mt-0.5 flex-none text-ink-3" />
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-x-2">
              <span class="font-medium">{{ s.rule_name || s.rule_id || '—' }}</span>
              <span v-if="s.scope" class="text-[11.5px] text-ink-3">{{ enumLabel(s.scope) }}</span>
              <span class="text-[11.5px]" :class="s.matched ? 'text-ok' : 'text-ink-3'">
                {{ s.matched ? t('route.simMatchedYes') : t('route.simMatchedNo') }}
              </span>
            </div>
            <div class="text-ink-2">{{ s.reason }}</div>
          </div>
        </li>
      </ol>
    </div>
  </AppDialog>
</template>
