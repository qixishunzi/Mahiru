<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInputNumber, NSelect } from 'naive-ui'
import type { ResetPolicy } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import { RESET_KINDS, cleanReset, describeReset, normalizeReset } from './plan'

const props = withDefaults(defineProps<{ modelValue: ResetPolicy | null | undefined; disabled?: boolean }>(), { disabled: false })
const emit = defineEmits<{ 'update:modelValue': [ResetPolicy] }>()
const { t } = useI18n()

const value = computed(() => normalizeReset(props.modelValue))
const set = (patch: Partial<ResetPolicy>) => emit('update:modelValue', cleanReset({ ...value.value, ...patch }))

const kindOptions = computed(() => RESET_KINDS.map((k) => ({ label: enumLabel(k), value: k })))
const weekdayOptions = computed(() => [1, 2, 3, 4, 5, 6, 0].map((d) => ({ label: t(`plan.weekday.${d}`), value: d })))
const description = computed(() => describeReset(value.value, (k, p) => (p ? t(k, p) : t(k))))
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div class="grid grid-cols-2 gap-2">
      <NSelect
        :value="value.kind"
        :options="kindOptions"
        :disabled="disabled"
        :class="{ 'col-span-2': !['monthly', 'weekly', 'custom'].includes(value.kind) }"
        @update:value="(k: string) => set({ kind: k })"
      />
      <NInputNumber
        v-if="value.kind === 'monthly'"
        :value="value.day ?? 1"
        :min="1"
        :max="31"
        :precision="0"
        :disabled="disabled"
        @update:value="(v: number | null) => set({ day: v ?? 1 })"
      >
        <template #prefix
          ><span class="text-[12px] text-ink-3">{{ t('plan.reset.day') }}</span></template
        >
      </NInputNumber>
      <NSelect
        v-else-if="value.kind === 'weekly'"
        :value="value.weekday ?? 1"
        :options="weekdayOptions"
        :disabled="disabled"
        @update:value="(v: number) => set({ weekday: v })"
      />
      <NInputNumber
        v-else-if="value.kind === 'custom'"
        :value="value.interval_days ?? 30"
        :min="1"
        :precision="0"
        :disabled="disabled"
        @update:value="(v: number | null) => set({ interval_days: v ?? 1 })"
      >
        <template #prefix
          ><span class="text-[12px] text-ink-3">{{ t('plan.reset.interval') }}</span></template
        >
      </NInputNumber>
    </div>
    <div class="text-[12px] text-ink-3">
      {{ description }}<template v-if="value.kind === 'monthly' && (value.day ?? 1) > 28"> · {{ t('plan.reset.dayHint') }}</template>
    </div>
  </div>
</template>
