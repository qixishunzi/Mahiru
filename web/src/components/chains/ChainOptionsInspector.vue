<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NFormItem, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import type { ChainOptions, HealthCheckSpec } from '@/api/types'
import { HEALTH_KINDS, type ChainMetaForm } from './chainModel'

const props = defineProps<{ options: ChainOptions; meta: ChainMetaForm; readonly: boolean }>()
const emit = defineEmits<{
  options: [patch: Partial<ChainOptions>, coalesce?: string]
  meta: [patch: Partial<ChainMetaForm>]
}>()
const { t } = useI18n()

const hc = computed<HealthCheckSpec>(() => props.options.health_check ?? { enabled: false })
function setHc(patch: Partial<HealthCheckSpec>, field?: string) {
  emit('options', { health_check: { ...hc.value, ...patch } }, field ? `opt:hc:${field}` : undefined)
}
const hcOptions = computed(() => HEALTH_KINDS.map((k) => ({ label: k.toUpperCase(), value: k })))
const ppOptions = computed(() => [
  { label: t('chain.options.ppOff'), value: 0 },
  { label: t('chain.options.ppV1'), value: 1 },
  { label: t('chain.options.ppV2'), value: 2 },
])
const httpLike = computed(() => hc.value.kind === 'http' || hc.value.kind === 'https' || hc.value.kind === 'proxy')
const PROBE_URL_HINT = 'https://www.gstatic.com/generate_204'
</script>

<template>
  <div class="flex flex-col">
    <div class="m-eyebrow mb-2">{{ t('chain.editor.chainSettings') }}</div>
    <NFormItem :label="t('chain.list.name')" :show-feedback="false" class="mb-3" required>
      <NInput :value="meta.name" size="small" :disabled="readonly" @update:value="(v: string) => emit('meta', { name: v })" />
    </NFormItem>
    <NFormItem :label="t('chain.list.entryDomain')" :show-feedback="false" class="mb-3">
      <NInput
        :value="meta.entry_domain"
        size="small"
        :disabled="readonly"
        placeholder="entry.example.com"
        @update:value="(v: string) => emit('meta', { entry_domain: v.trim() })"
      />
    </NFormItem>
    <NFormItem :label="t('chain.list.remark')" :show-feedback="false" class="mb-4">
      <NInput :value="meta.remark" type="textarea" :rows="2" size="small" :disabled="readonly" @update:value="(v: string) => emit('meta', { remark: v })" />
    </NFormItem>

    <div class="m-eyebrow mb-2">{{ t('chain.options.title') }}</div>
    <div class="mb-3 rounded-md border border-line p-2.5">
      <div class="mb-2 flex items-center justify-between">
        <span class="text-[13px] font-medium">{{ t('chain.options.healthCheck') }}</span>
        <NSwitch size="small" :value="!!hc.enabled" :disabled="readonly" @update:value="(v: boolean) => setHc({ enabled: v })" />
      </div>
      <div v-if="hc.enabled" class="grid grid-cols-2 gap-x-2 gap-y-2">
        <NFormItem :label="t('chain.options.hcKind')" :show-feedback="false" class="col-span-2">
          <NSelect :value="hc.kind || 'tcp'" size="small" :options="hcOptions" :disabled="readonly" @update:value="(v: string) => setHc({ kind: v })" />
        </NFormItem>
        <NFormItem :label="t('chain.options.interval')" :show-feedback="false">
          <NInputNumber :value="hc.interval_sec ?? 10" size="small" :min="1" :disabled="readonly" @update:value="(v: number | null) => setHc({ interval_sec: v ?? 10 }, 'interval')" />
        </NFormItem>
        <NFormItem :label="t('chain.options.timeout')" :show-feedback="false">
          <NInputNumber :value="hc.timeout_ms ?? 3000" size="small" :min="100" :step="500" :disabled="readonly" @update:value="(v: number | null) => setHc({ timeout_ms: v ?? 3000 }, 'timeout')" />
        </NFormItem>
        <NFormItem :label="t('chain.options.rise')" :show-feedback="false">
          <NInputNumber :value="hc.rise ?? 2" size="small" :min="1" :disabled="readonly" @update:value="(v: number | null) => setHc({ rise: v ?? 2 }, 'rise')" />
        </NFormItem>
        <NFormItem :label="t('chain.options.fall')" :show-feedback="false">
          <NInputNumber :value="hc.fall ?? 3" size="small" :min="1" :disabled="readonly" @update:value="(v: number | null) => setHc({ fall: v ?? 3 }, 'fall')" />
        </NFormItem>
        <NFormItem :label="t('chain.options.cooldown')" :show-feedback="false" class="col-span-2">
          <NInputNumber :value="hc.cooldown_sec ?? 0" size="small" :min="0" :disabled="readonly" @update:value="(v: number | null) => setHc({ cooldown_sec: v ?? 0 }, 'cooldown')" />
        </NFormItem>
        <template v-if="httpLike">
          <NFormItem :label="t('chain.options.url')" :show-feedback="false" class="col-span-2">
            <NInput :value="hc.url ?? ''" size="small" :disabled="readonly" :placeholder="PROBE_URL_HINT" @update:value="(v: string) => setHc({ url: v.trim() }, 'url')" />
          </NFormItem>
          <NFormItem :label="t('chain.options.expectStatus')" :show-feedback="false" class="col-span-2">
            <NInputNumber :value="hc.expect_status ?? null" size="small" :min="100" :max="599" :disabled="readonly" @update:value="(v: number | null) => setHc({ expect_status: v ?? undefined }, 'status')" />
          </NFormItem>
        </template>
        <NFormItem v-if="hc.kind === 'udp'" :label="t('chain.options.udpPayload')" :show-feedback="false" class="col-span-2">
          <NInput :value="hc.udp_payload_hex ?? ''" size="small" class="mono" :disabled="readonly" @update:value="(v: string) => setHc({ udp_payload_hex: v.trim() }, 'udp')" />
        </NFormItem>
      </div>
    </div>

    <div class="grid grid-cols-2 gap-x-2">
      <NFormItem :label="t('chain.options.idleTimeout')" :show-feedback="false" class="mb-3">
        <NInputNumber :value="options.idle_timeout_sec ?? 300" size="small" :min="0" :disabled="readonly" @update:value="(v: number | null) => emit('options', { idle_timeout_sec: v ?? 0 }, 'opt:idle')" />
      </NFormItem>
      <NFormItem :label="t('chain.options.drain')" :show-feedback="false" class="mb-3">
        <NInputNumber :value="options.drain_sec ?? 300" size="small" :min="0" :disabled="readonly" @update:value="(v: number | null) => emit('options', { drain_sec: v ?? 0 }, 'opt:drain')" />
      </NFormItem>
    </div>
    <NFormItem :label="t('chain.options.proxyProtocol')" :show-feedback="false" class="mb-3">
      <NSelect :value="options.proxy_protocol ?? 0" size="small" :options="ppOptions" :disabled="readonly" @update:value="(v: number) => emit('options', { proxy_protocol: v })" />
    </NFormItem>
    <div class="mb-2 flex items-center justify-between">
      <span class="text-[13px]">{{ t('chain.options.createNodes') }}</span>
      <NSwitch size="small" :value="options.create_nodes" :disabled="readonly" @update:value="(v: boolean) => emit('options', { create_nodes: v })" />
    </div>
    <NFormItem v-if="options.create_nodes" :label="t('chain.options.nodePrefix')" :show-feedback="false" class="mb-3">
      <NInput :value="options.node_name_prefix ?? ''" size="small" :disabled="readonly" @update:value="(v: string) => emit('options', { node_name_prefix: v }, 'opt:prefix')" />
    </NFormItem>
    <div class="flex items-center justify-between">
      <span class="text-[13px]">{{ t('chain.options.unifiedEntry') }}</span>
      <NSwitch size="small" :value="!!options.unified_entry" :disabled="readonly" @update:value="(v: boolean) => emit('options', { unified_entry: v })" />
    </div>
  </div>
</template>
