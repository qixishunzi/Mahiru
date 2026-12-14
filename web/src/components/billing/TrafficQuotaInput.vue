<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NCheckbox } from 'naive-ui'
import UnitInput from '@/components/resource/UnitInput.vue'

// Traffic quota (bytes) with an "unlimited" switch.
withDefaults(
  defineProps<{
    bytes: number | null | undefined
    unlimited: boolean | null | undefined
    /** The plan type forces unlimited traffic. */
    forced?: boolean
    hasUnlimitedField?: boolean
    disabled?: boolean
  }>(),
  { forced: false, hasUnlimitedField: true, disabled: false },
)
const emit = defineEmits<{ patch: [Record<string, unknown>] }>()
const { t } = useI18n()
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <UnitInput
      kind="bytes"
      :model-value="forced || unlimited ? null : (bytes ?? 0)"
      :placeholder="forced || unlimited ? t('plan.trafficUnlimited') : undefined"
      :disabled="disabled || forced || !!unlimited"
      @update:model-value="(v) => emit('patch', { traffic_bytes: v ?? 0 })"
    />
    <NCheckbox
      v-if="hasUnlimitedField"
      :checked="forced || !!unlimited"
      :disabled="disabled || forced"
      @update:checked="(v: boolean) => emit('patch', { unlimited: v })"
    >
      {{ t('plan.trafficUnlimited') }}
    </NCheckbox>
  </div>
</template>
