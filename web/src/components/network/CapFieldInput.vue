<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import type { CapFieldSpec } from '@/api/types'
import RefSelect from '@/components/resource/RefSelect.vue'
import TagsInput from '@/components/resource/TagsInput.vue'

// Input for one capability-registry FieldSpec (string, int, bool, enum, tags).
// `certificate_id` references the certificate resource.

const props = withDefaults(
  defineProps<{ field: CapFieldSpec; modelValue: unknown; disabled?: boolean; status?: 'error' }>(),
  { disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [unknown] }>()
const { t } = useI18n()

const str = computed(() => (typeof props.modelValue === 'string' ? props.modelValue : props.modelValue == null ? '' : String(props.modelValue)))
const num = computed(() => (typeof props.modelValue === 'number' ? props.modelValue : null))
const list = computed(() => (Array.isArray(props.modelValue) ? props.modelValue.map(String) : []))
const placeholder = computed(() => (typeof props.field.default === 'string' && props.field.default ? props.field.default : ''))
const isCert = computed(() => props.field.name === 'certificate_id' || props.field.name.endsWith('.certificate_id'))
</script>

<template>
  <NSwitch v-if="field.type === 'bool'" :value="!!modelValue" :disabled="disabled" @update:value="(x: boolean) => emit('update:modelValue', x)" />
  <NSelect
    v-else-if="field.type === 'enum'"
    :value="str"
    :options="(field.enum ?? []).map((e) => ({ label: e === '' ? t('common.none') : e, value: e }))"
    :disabled="disabled"
    :status="status"
    @update:value="(x: string) => emit('update:modelValue', x)"
  />
  <TagsInput v-else-if="field.type === 'tags'" :model-value="list" :disabled="disabled" @update:model-value="(x) => emit('update:modelValue', x)" />
  <NInputNumber
    v-else-if="field.type === 'int'"
    :value="num"
    :min="0"
    :disabled="disabled"
    :status="status"
    class="w-full"
    @update:value="(x: number | null) => emit('update:modelValue', x ?? undefined)"
  />
  <RefSelect
    v-else-if="isCert"
    resource="certificates"
    :model-value="str || null"
    :disabled="disabled"
    @update:model-value="(x) => emit('update:modelValue', (x as string | null) ?? undefined)"
  />
  <NInput
    v-else
    :value="str"
    :placeholder="placeholder"
    :disabled="disabled"
    :status="status"
    @update:value="(x: string) => emit('update:modelValue', x === '' ? undefined : x)"
  />
</template>
