<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import type { HealthCheckSpec } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import Labeled from './Labeled.vue'

// Health probing as executed by the agent (NETWORK.md): real TCP / UDP /
// HTTP(S) / proxied requests, rise/fall hysteresis and a cooldown.

const props = withDefaults(defineProps<{ modelValue: HealthCheckSpec | null | undefined; disabled?: boolean }>(), {
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [HealthCheckSpec] }>()
const { t } = useI18n()

const KINDS = ['tcp', 'udp', 'http', 'https', 'proxy'] as const

const v = computed<HealthCheckSpec>(() => props.modelValue ?? { enabled: false })
const kind = computed(() => v.value.kind || 'tcp')
const isHttp = computed(() => kind.value === 'http' || kind.value === 'https' || kind.value === 'proxy')

function patch(p: Partial<HealthCheckSpec>) {
  emit('update:modelValue', { ...v.value, ...p })
}

type NumKey = 'interval_sec' | 'timeout_ms' | 'rise' | 'fall' | 'cooldown_sec' | 'expect_status'
function setNum(key: NumKey, x: number | null) {
  patch({ [key]: x ?? undefined })
}
const PROBE_URL_HINT = 'https://www.gstatic.com/generate_204'
</script>

<template>
  <div class="m-panel flex w-full flex-col gap-3 bg-surface-2 p-3">
    <div class="flex items-center justify-between gap-3">
      <span class="text-[13px] text-ink-2">{{ t('netc.hc.enabled') }}</span>
      <NSwitch :value="!!v.enabled" :disabled="disabled" @update:value="(x: boolean) => patch({ enabled: x, kind: v.kind || 'tcp' })" />
    </div>
    <template v-if="v.enabled">
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
        <Labeled :label="t('netc.hc.kind')">
          <NSelect
            size="small"
            :value="kind"
            :disabled="disabled"
            :options="KINDS.map((k) => ({ label: enumLabel(k), value: k }))"
            @update:value="(x: string) => patch({ kind: x })"
          />
        </Labeled>
        <Labeled :label="t('netc.hc.interval')">
          <NInputNumber
            size="small"
            :value="v.interval_sec ?? null"
            :min="1"
            :disabled="disabled"
            placeholder="10"
            @update:value="(x: number | null) => setNum('interval_sec', x)"
          />
        </Labeled>
        <Labeled :label="t('netc.hc.timeout')">
          <NInputNumber
            size="small"
            :value="v.timeout_ms ?? null"
            :min="100"
            :step="100"
            :disabled="disabled"
            placeholder="3000"
            @update:value="(x: number | null) => setNum('timeout_ms', x)"
          />
        </Labeled>
        <Labeled :label="t('netc.hc.rise')">
          <NInputNumber size="small" :value="v.rise ?? null" :min="1" :disabled="disabled" placeholder="2" @update:value="(x: number | null) => setNum('rise', x)" />
        </Labeled>
        <Labeled :label="t('netc.hc.fall')">
          <NInputNumber size="small" :value="v.fall ?? null" :min="1" :disabled="disabled" placeholder="3" @update:value="(x: number | null) => setNum('fall', x)" />
        </Labeled>
        <Labeled :label="t('netc.hc.cooldown')">
          <NInputNumber
            size="small"
            :value="v.cooldown_sec ?? null"
            :min="0"
            :disabled="disabled"
            placeholder="0"
            @update:value="(x: number | null) => setNum('cooldown_sec', x)"
          />
        </Labeled>
      </div>
      <div v-if="isHttp" class="grid grid-cols-1 gap-3 sm:grid-cols-[1fr_140px]">
        <Labeled :label="t('netc.hc.url')" :hint="t('netc.hc.urlHint')">
          <NInput
            size="small"
            :value="v.url ?? ''"
            :disabled="disabled"
            :placeholder="PROBE_URL_HINT"
            @update:value="(x: string) => patch({ url: x || undefined })"
          />
        </Labeled>
        <Labeled :label="t('netc.hc.expectStatus')">
          <NInputNumber
            size="small"
            :value="v.expect_status ?? null"
            :min="100"
            :max="599"
            :disabled="disabled"
            placeholder="204"
            @update:value="(x: number | null) => setNum('expect_status', x)"
          />
        </Labeled>
      </div>
      <Labeled v-if="kind === 'udp'" :label="t('netc.hc.udpPayload')" :hint="t('netc.hc.udpPayloadHint')">
        <NInput
          size="small"
          class="mono"
          :value="v.udp_payload_hex ?? ''"
          :disabled="disabled"
          @update:value="(x: string) => patch({ udp_payload_hex: x || undefined })"
        />
      </Labeled>
    </template>
  </div>
</template>
