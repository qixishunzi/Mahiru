<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NInputGroup } from 'naive-ui'
import { meetsPasswordPolicy, passwordScore } from '@/utils/password'
import CopyText from '@/components/common/CopyText.vue'
import { generatePassword } from './password'

// Password input with a generator, strength meter and the policy hint.
const props = withDefaults(defineProps<{ modelValue: string; optional?: boolean }>(), { optional: false })
const emit = defineEmits<{ 'update:modelValue': [string] }>()
const { t } = useI18n()

const score = computed(() => passwordScore(props.modelValue))
const invalid = computed(() => !!props.modelValue && !meetsPasswordPolicy(props.modelValue))
</script>

<template>
  <div class="flex w-full flex-col gap-1.5">
    <NInputGroup>
      <NInput
        :value="modelValue"
        type="password"
        show-password-on="click"
        :status="invalid ? 'error' : undefined"
        :input-props="{ autocomplete: 'new-password' }"
        :placeholder="optional ? t('common.optional') : ''"
        @update:value="(v: string) => emit('update:modelValue', v)"
      />
      <NButton @click="emit('update:modelValue', generatePassword())">{{ t('usr.generate') }}</NButton>
    </NInputGroup>
    <div v-if="modelValue" class="grid grid-cols-4 gap-1" aria-hidden="true">
      <span
        v-for="i in 4"
        :key="i"
        class="h-1 rounded-full"
        :class="i <= score ? (score >= 3 ? 'bg-ok' : 'bg-warn') : 'bg-surface-3'"
      />
    </div>
    <div class="flex items-center justify-between gap-2 text-[11.5px]" :class="invalid ? 'text-bad' : 'text-ink-3'">
      <span>{{ invalid ? t('auth.passwordWeak') : t('auth.passwordPolicy') }}</span>
      <CopyText v-if="modelValue && !invalid" :text="modelValue" icon-only />
    </div>
  </div>
</template>
