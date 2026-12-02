<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDatePicker, NInputNumber, NRadioButton, NRadioGroup } from 'naive-ui'
import { parseDate } from '@/utils/format'
import { validityMode, type ValidityMode } from './plan'

// Validity of a plan: N days from activation, a fixed expiry date, or permanent.
// The three model fields are kept mutually exclusive.
const props = withDefaults(
  defineProps<{
    durationDays: number | null | undefined
    fixedExpireAt: string | null | undefined
    permanent: boolean | null | undefined
    /** Field names the resource declares (others are never written). */
    fields: ReadonlySet<string>
    disabled?: boolean
  }>(),
  { disabled: false },
)
const emit = defineEmits<{ patch: [Record<string, unknown>] }>()
const { t } = useI18n()

const mode = computed<ValidityMode>(() =>
  validityMode({ duration_days: props.durationDays, fixed_expire_at: props.fixedExpireAt, permanent: props.permanent }),
)

function only(patch: Record<string, unknown>): Record<string, unknown> {
  return Object.fromEntries(Object.entries(patch).filter(([k]) => props.fields.has(k)))
}

function setMode(m: ValidityMode) {
  if (m === 'permanent') emit('patch', only({ permanent: true, duration_days: 0, fixed_expire_at: null }))
  else if (m === 'fixed') {
    emit(
      'patch',
      only({
        permanent: false,
        duration_days: 0,
        fixed_expire_at: props.fixedExpireAt || new Date(Date.now() + 30 * 86400000).toISOString(),
      }),
    )
  } else emit('patch', only({ permanent: false, fixed_expire_at: null, duration_days: props.durationDays || 30 }))
}

const modes = computed(() =>
  (['duration', 'fixed', 'permanent'] as const).filter((m) =>
    m === 'duration'
      ? props.fields.has('duration_days')
      : m === 'fixed'
        ? props.fields.has('fixed_expire_at')
        : props.fields.has('permanent'),
  ),
)
const ts = computed(() => parseDate(props.fixedExpireAt)?.getTime() ?? null)
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <NRadioGroup :value="mode" size="small" :disabled="disabled" @update:value="setMode">
      <NRadioButton v-for="m in modes" :key="m" :value="m">{{ t(`plan.validityMode.${m}`) }}</NRadioButton>
    </NRadioGroup>
    <NInputNumber
      v-if="mode === 'duration'"
      :value="durationDays ?? 0"
      :min="1"
      :precision="0"
      :disabled="disabled"
      class="w-full"
      @update:value="(v: number | null) => emit('patch', only({ duration_days: v ?? 1 }))"
    >
      <template #suffix
        ><span class="text-ink-3">{{ t('common.days') }}</span></template
      >
    </NInputNumber>
    <NDatePicker
      v-else-if="mode === 'fixed'"
      type="datetime"
      :value="ts"
      :disabled="disabled"
      class="w-full"
      @update:value="(v: number | null) => emit('patch', only({ fixed_expire_at: v === null ? null : new Date(v).toISOString() }))"
    />
  </div>
</template>
