<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDatePicker, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import type { MetaField } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import { parseDate } from '@/utils/format'
import JsonEditor from '@/components/common/JsonEditor.vue'
import RefSelect from './RefSelect.vue'
import TagsInput from './TagsInput.vue'
import UnitInput from './UnitInput.vue'
import type { FormMode } from './types'

const props = withDefaults(
  defineProps<{
    field: MetaField
    modelValue: unknown
    mode?: FormMode
    disabled?: boolean
    options?: { label: string; value: string }[]
    refFilters?: Record<string, string | undefined>
    /** Original value (edit mode): secrets show "unchanged" hints when set. */
    original?: unknown
  }>(),
  { mode: 'create', disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [unknown]; valid: [boolean] }>()
const { t } = useI18n()

const set = (v: unknown) => emit('update:modelValue', v)

const enumOptions = computed(
  () =>
    props.options ??
    (props.field.enum ?? []).map((v) => ({ label: v === '' ? t('common.none') : enumLabel(v, props.field.name), value: v })),
)

const asString = computed(() =>
  typeof props.modelValue === 'string' ? props.modelValue : props.modelValue == null ? '' : String(props.modelValue),
)
const asNumber = computed(() => (typeof props.modelValue === 'number' ? props.modelValue : null))
const zeroUnlimitedInt = computed(() => props.field.name === 'conn_limit' || props.field.name === 'device_limit')
const asList = computed(() => (Array.isArray(props.modelValue) ? (props.modelValue as string[]) : []))
const asTs = computed(() => parseDate(props.modelValue as string | null)?.getTime() ?? null)
const secretIsSet = computed(() => props.mode === 'edit' && typeof props.original === 'string' && props.original !== '')
const refFilterValues = computed(() => {
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(props.refFilters ?? {})) if (v) out[k] = v
  return out
})
</script>

<template>
  <NSwitch v-if="field.type === 'bool'" :value="!!modelValue" :disabled="disabled" @update:value="set" />
  <NSelect
    v-else-if="field.type === 'enum' || (options && options.length)"
    :value="asString === '' && !(field.enum ?? []).includes('') ? null : asString"
    :options="enumOptions"
    :disabled="disabled"
    :clearable="!field.required"
    :placeholder="t('common.pickPlaceholder')"
    @update:value="(v: string | null) => set(v ?? '')"
  />
  <RefSelect
    v-else-if="field.type === 'ref' && field.ref"
    :resource="field.ref"
    :model-value="(modelValue as string | null) ?? null"
    :filters="refFilterValues"
    :disabled="disabled"
    :clearable="!field.required"
    @update:model-value="(v) => set(v ?? null)"
  />
  <RefSelect
    v-else-if="field.type === 'refs' && field.ref"
    :resource="field.ref"
    :model-value="asList"
    :filters="refFilterValues"
    multiple
    :disabled="disabled"
    @update:model-value="(v) => set(v ?? [])"
  />
  <TagsInput v-else-if="field.type === 'tags'" :model-value="asList" :disabled="disabled" @update:model-value="set" />
  <TagsInput v-else-if="field.type === 'cidrs'" :model-value="asList" cidr :disabled="disabled" @update:model-value="set" />
  <NInputNumber
    v-else-if="field.type === 'int' || field.type === 'float'"
    :value="zeroUnlimitedInt && asNumber === 0 ? null : asNumber"
    :min="field.min"
    :max="field.max"
    :clearable="zeroUnlimitedInt"
    :precision="field.type === 'int' ? 0 : undefined"
    :disabled="disabled"
    :placeholder="zeroUnlimitedInt ? t('common.unlimited') : t('common.inputPlaceholder')"
    class="w-full"
    @update:value="(v: number | null) => set(v ?? 0)"
  />
  <UnitInput
    v-else-if="field.type === 'bytes'"
    kind="bytes"
    zero-unlimited
    :model-value="asNumber"
    :disabled="disabled"
    :placeholder="t('common.unlimited')"
    @update:model-value="(v) => set(v ?? 0)"
  />
  <UnitInput
    v-else-if="field.type === 'bps'"
    kind="rate"
    zero-unlimited
    :model-value="asNumber"
    :disabled="disabled"
    :placeholder="t('common.unlimited')"
    @update:model-value="(v) => set(v ?? 0)"
  />
  <NDatePicker
    v-else-if="field.type === 'datetime'"
    type="datetime"
    :value="asTs"
    :disabled="disabled"
    clearable
    class="w-full"
    @update:value="(v: number | null) => set(v === null ? null : new Date(v).toISOString())"
  />
  <JsonEditor
    v-else-if="field.type === 'json'"
    :model-value="modelValue"
    :readonly="disabled"
    :rows="6"
    @update:model-value="set"
    @valid="(ok) => emit('valid', ok)"
  />
  <NInput
    v-else-if="field.type === 'secret'"
    type="password"
    show-password-on="click"
    :value="asString === '******' ? '' : asString"
    :disabled="disabled"
    :placeholder="secretIsSet ? t('common.unchangedSecret') : t('common.inputPlaceholder')"
    :input-props="{ autocomplete: 'new-password' }"
    @update:value="set"
  />
  <NInput
    v-else-if="field.type === 'text' || field.type === 'code'"
    type="textarea"
    :value="asString"
    :rows="field.type === 'code' ? 8 : 3"
    :disabled="disabled"
    :class="field.type === 'code' ? 'mono' : ''"
    :input-props="{ spellcheck: field.type !== 'code' }"
    @update:value="set"
  />
  <NInput v-else :value="asString" :disabled="disabled" :placeholder="t('common.inputPlaceholder')" @update:value="set" />
</template>
