<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInputNumber } from 'naive-ui'
import { formatRatio } from '@/utils/format'
import { decimalToRatio } from './plan'

// Edits a rational billing ratio (integers num/den, pkg/ratio on the backend)
// either as a decimal multiplier or as an exact fraction.
const props = withDefaults(defineProps<{ num: number | null | undefined; den: number | null | undefined; disabled?: boolean }>(), {
  disabled: false,
})
const emit = defineEmits<{ update: [{ num: number; den: number }] }>()
const { t } = useI18n()

const n = computed(() => (typeof props.num === 'number' && props.num >= 0 ? props.num : 1))
const d = computed(() => (props.den && props.den > 0 ? props.den : 1))
const exact = ref(false)
const decimal = computed(() => Math.round((n.value / d.value) * 1000) / 1000)
const lossy = computed(() => {
  const r = decimalToRatio(decimal.value)
  return r.num * d.value !== n.value * r.den
})

function onDecimal(v: number | null) {
  emit('update', decimalToRatio(v ?? 1))
}
</script>

<template>
  <div class="flex w-full flex-col gap-1">
    <div class="flex w-full items-center gap-2">
      <NInputNumber
        v-if="!exact && !lossy"
        :value="decimal"
        :min="0"
        :step="0.1"
        :disabled="disabled"
        class="min-w-0 flex-1"
        @update:value="onDecimal"
      >
        <template #suffix><span class="text-ink-3">×</span></template>
      </NInputNumber>
      <template v-else>
        <NInputNumber
          :value="n"
          :min="0"
          :precision="0"
          :disabled="disabled"
          class="min-w-0 flex-1"
          @update:value="(v: number | null) => emit('update', { num: v ?? 1, den: d })"
        />
        <span class="text-ink-3">/</span>
        <NInputNumber
          :value="d"
          :min="1"
          :precision="0"
          :disabled="disabled"
          class="min-w-0 flex-1"
          @update:value="(v: number | null) => emit('update', { num: n, den: v ?? 1 })"
        />
      </template>
      <NButton v-if="!lossy" text size="small" class="shrink-0" @click="exact = !exact">
        {{ exact ? t('plan.ratio.multiplier') : t('plan.ratio.exact') }}
      </NButton>
    </div>
    <span v-if="exact || lossy" class="num text-[12px] text-ink-3">{{ t('plan.ratio.preview', { v: formatRatio(n, d) }) }}</span>
  </div>
</template>
