<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInputNumber, NSwitch } from 'naive-ui'
import type { PlanPermissions } from '@/api/types'
import { normalizePermissions } from './plan'

const props = withDefaults(defineProps<{ modelValue: PlanPermissions | null | undefined; disabled?: boolean }>(), { disabled: false })
const emit = defineEmits<{ 'update:modelValue': [PlanPermissions] }>()
const { t } = useI18n()

const value = computed(() => normalizePermissions(props.modelValue))
const set = (patch: Partial<PlanPermissions>) => emit('update:modelValue', { ...value.value, ...patch })

const switches = ['dedicated_exit', 'chain_use'] as const
const quotas = ['self_forward_quota', 'self_route_node_quota', 'external_import_quota'] as const
</script>

<template>
  <div class="w-full rounded-md border border-line">
    <div v-for="k in switches" :key="k" class="flex items-center justify-between gap-3 border-b border-line px-3 py-2 text-[13px]">
      <span>{{ t(`plan.perm.${k}`) }}</span>
      <NSwitch size="small" :value="value[k]" :disabled="disabled" @update:value="(v: boolean) => set({ [k]: v })" />
    </div>
    <div
      v-for="k in quotas"
      :key="k"
      class="flex items-center justify-between gap-3 border-b border-line px-3 py-2 text-[13px] last:border-b-0"
    >
      <span>{{ t(`plan.perm.${k}`) }}</span>
      <NInputNumber
        size="small"
        :value="value[k]"
        :min="0"
        :precision="0"
        :disabled="disabled"
        style="width: 110px"
        @update:value="(v: number | null) => set({ [k]: v ?? 0 })"
      />
    </div>
  </div>
</template>
