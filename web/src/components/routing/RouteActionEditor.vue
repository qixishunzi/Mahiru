<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NFormItem, NInput, NSelect } from 'naive-ui'
import type { RouteAction } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'
import { ACTION_TYPES, actionProblem } from './routingModel'

// `inline`: the action type and its target side by side (compact rule dialog)
const props = withDefaults(defineProps<{ modelValue: RouteAction; disabled?: boolean; showError?: boolean; inline?: boolean }>(), {
  disabled: false,
  showError: false,
  inline: false,
})
const emit = defineEmits<{ 'update:modelValue': [RouteAction] }>()
const { t } = useI18n()

const a = computed(() => props.modelValue ?? { type: 'direct' })
const set = (patch: Partial<RouteAction>) => emit('update:modelValue', { ...a.value, ...patch })
const typeOptions = computed(() => ACTION_TYPES.map((x) => ({ label: t(`route.action.${x}`), value: x })))
/** Outbound group strategies (internal/outbound meta). */
const strategyOptions = computed(() =>
  ['random', 'round_robin', 'least_ping', 'least_load', 'failover', 'url_test'].map((s) => ({ label: enumLabel(s), value: s })),
)
const problem = computed(() => (props.showError ? actionProblem(a.value) : null))
</script>

<template>
  <div :class="inline ? 'grid grid-cols-1 gap-x-3 sm:grid-cols-2' : 'flex flex-col'">
    <NFormItem :label="t('route.actionType')" :show-feedback="false" class="mb-3">
      <NSelect
        :value="a.type || 'direct'"
        :options="typeOptions"
        :disabled="disabled"
        @update:value="(v: string) => emit('update:modelValue', { type: v })"
      />
    </NFormItem>
    <NFormItem
      v-if="a.type === 'outbound'"
      :label="t('route.actionField.outbound_id')"
      :validation-status="problem ? 'error' : undefined"
      :feedback="problem ? t(`route.actionError.${problem}`) : undefined"
    >
      <RefSelect
        resource="outbounds"
        :model-value="a.outbound_id ?? null"
        :disabled="disabled"
        @update:model-value="(v) => set({ outbound_id: (v as string | null) ?? undefined })"
      />
    </NFormItem>
    <NFormItem
      v-else-if="a.type === 'node'"
      :label="t('route.actionField.node_id')"
      :validation-status="problem ? 'error' : undefined"
      :feedback="problem ? t(`route.actionError.${problem}`) : undefined"
    >
      <RefSelect
        resource="nodes"
        :model-value="a.node_id ?? null"
        :disabled="disabled"
        @update:model-value="(v) => set({ node_id: (v as string | null) ?? undefined })"
      />
    </NFormItem>
    <NFormItem
      v-else-if="a.type === 'chain'"
      :label="t('route.actionField.chain_id')"
      :validation-status="problem ? 'error' : undefined"
      :feedback="problem ? t(`route.actionError.${problem}`) : undefined"
    >
      <RefSelect
        resource="forward-chains"
        :model-value="a.chain_id ?? null"
        :disabled="disabled"
        @update:model-value="(v) => set({ chain_id: (v as string | null) ?? undefined })"
      />
    </NFormItem>
    <NFormItem
      v-else-if="a.type === 'egress_ip'"
      :label="t('route.actionField.egress_ip')"
      :validation-status="problem ? 'error' : undefined"
      :feedback="problem ? t(`route.actionError.${problem}`) : undefined"
    >
      <NInput
        :value="a.egress_ip ?? ''"
        class="mono"
        :disabled="disabled"
        placeholder="203.0.113.10"
        @update:value="(v: string) => set({ egress_ip: v })"
      />
    </NFormItem>
    <NFormItem
      v-else-if="a.type === 'interface'"
      :label="t('route.actionField.interface')"
      :validation-status="problem ? 'error' : undefined"
      :feedback="problem ? t(`route.actionError.${problem}`) : undefined"
    >
      <NInput
        :value="a.interface ?? ''"
        class="mono"
        :disabled="disabled"
        placeholder="eth1"
        @update:value="(v: string) => set({ interface: v })"
      />
    </NFormItem>
    <template v-else-if="a.type === 'balance' || a.type === 'failover'">
      <NFormItem
        :label="t('route.actionField.members')"
        :validation-status="problem ? 'error' : undefined"
        :feedback="problem ? t(`route.actionError.${problem}`) : undefined"
      >
        <RefSelect
          resource="outbounds"
          multiple
          :model-value="a.members ?? []"
          :disabled="disabled"
          @update:model-value="(v) => set({ members: (v as string[] | null) ?? [] })"
        />
      </NFormItem>
      <NFormItem v-if="a.type === 'balance'" :label="t('route.actionField.strategy')" :show-feedback="false">
        <NSelect
          :value="a.strategy ?? null"
          :options="strategyOptions"
          clearable
          :disabled="disabled"
          @update:value="(v: string | null) => set({ strategy: v ?? undefined })"
        />
      </NFormItem>
    </template>
    <NFormItem
      v-else-if="a.type === 'dns'"
      :label="t('route.actionField.dns_policy_id')"
      :validation-status="problem ? 'error' : undefined"
      :feedback="problem ? t(`route.actionError.${problem}`) : undefined"
    >
      <RefSelect
        resource="dns-policies"
        :model-value="a.dns_policy_id ?? null"
        :disabled="disabled"
        @update:model-value="(v) => set({ dns_policy_id: (v as string | null) ?? undefined })"
      />
    </NFormItem>
  </div>
</template>
