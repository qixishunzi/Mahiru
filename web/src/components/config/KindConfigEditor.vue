<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import type { ConfigFieldSpec } from '@/api/config'
import { MASKED } from '@/api/system'

// Edits a kind-specific string map (DNS provider credentials, notification
// channel config). Secret values arrive masked ("******"); the box stays
// empty and the masked marker is kept unless the user types a new value.

const props = withDefaults(
  defineProps<{
    fields: ConfigFieldSpec[]
    modelValue: Record<string, string> | null | undefined
    labelOf: (name: string) => string
    hintOf?: (name: string) => string | undefined
    disabled?: boolean
    /** Field names currently flagged as missing. */
    missing?: string[]
  }>(),
  { disabled: false, missing: () => [] },
)
const emit = defineEmits<{ 'update:modelValue': [Record<string, string>] }>()
const { t } = useI18n()

const value = computed<Record<string, string>>(() => props.modelValue ?? {})

function set(name: string, v: string) {
  emit('update:modelValue', { ...value.value, [name]: v })
}

function onSecret(name: string, v: string) {
  // clearing the box after typing restores "unchanged" when a secret is stored
  const stored = (props.modelValue ?? {})[name]
  set(name, v === '' && stored === MASKED ? MASKED : v)
}

const secretStored = (name: string) => value.value[name] === MASKED
const secretDisplay = (name: string) => (value.value[name] === MASKED ? '' : (value.value[name] ?? ''))
</script>

<template>
  <div class="flex w-full flex-col gap-3">
    <div v-for="f in fields" :key="f.name" class="flex flex-col gap-1">
      <label class="text-[13px] text-ink">
        {{ labelOf(f.name) }}<span v-if="f.required" class="ml-0.5 text-bad">*</span>
      </label>
      <NInput
        v-if="f.type === 'secret'"
        type="password"
        show-password-on="click"
        :value="secretDisplay(f.name)"
        :disabled="disabled"
        :status="missing.includes(f.name) ? 'error' : undefined"
        :placeholder="secretStored(f.name) ? t('common.unchangedSecret') : t('common.inputPlaceholder')"
        :input-props="{ autocomplete: 'new-password' }"
        @update:value="(v: string) => onSecret(f.name, v)"
      />
      <NSwitch
        v-else-if="f.type === 'bool'"
        :value="value[f.name] === 'true'"
        :disabled="disabled"
        @update:value="(v: boolean) => set(f.name, v ? 'true' : 'false')"
      />
      <NSelect
        v-else-if="f.type === 'enum'"
        :value="value[f.name] || f.default || null"
        :options="(f.enum ?? []).map((o) => ({ label: o, value: o }))"
        :disabled="disabled"
        @update:value="(v: string) => set(f.name, v)"
      />
      <NInputNumber
        v-else-if="f.type === 'int'"
        :value="value[f.name] ? Number(value[f.name]) : null"
        :min="0"
        :precision="0"
        :disabled="disabled"
        :status="missing.includes(f.name) ? 'error' : undefined"
        class="w-full"
        @update:value="(v: number | null) => set(f.name, v === null ? '' : String(v))"
      />
      <NInput
        v-else
        :value="value[f.name] ?? ''"
        :disabled="disabled"
        :placeholder="f.default ?? t('common.inputPlaceholder')"
        :status="missing.includes(f.name) ? 'error' : undefined"
        @update:value="(v: string) => set(f.name, v)"
      />
      <span v-if="hintOf?.(f.name)" class="text-[12px] text-ink-3">{{ hintOf(f.name) }}</span>
    </div>
  </div>
</template>
