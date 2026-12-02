<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'

// Compact label + control pair used inside nested editors (forms within forms),
// where a full NFormItem would be too heavy. The hint sits behind the "?".
defineProps<{ label: string; hint?: string; error?: string; required?: boolean }>()
</script>

<template>
  <div class="flex min-w-0 flex-col gap-1">
    <span class="text-[12px] leading-tight text-ink-3">
      <FieldLabel :text="label" :help="hint" /><span v-if="required" class="ml-0.5 text-bad">*</span>
    </span>
    <slot />
    <span v-if="error" class="text-[11.5px] leading-snug text-bad">{{ error }}</span>
  </div>
</template>
