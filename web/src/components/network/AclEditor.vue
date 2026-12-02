<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ForwardACL } from '@/api/types'
import TagsInput from '@/components/resource/TagsInput.vue'
import Labeled from './Labeled.vue'

const props = withDefaults(
  defineProps<{ modelValue: ForwardACL | null | undefined; disabled?: boolean; allowError?: string }>(),
  { disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [ForwardACL] }>()
const { t } = useI18n()

const v = computed<ForwardACL>(() => props.modelValue ?? {})

function set(key: 'allow' | 'deny', list: string[]) {
  emit('update:modelValue', { ...v.value, [key]: list })
}
</script>

<template>
  <div class="grid w-full grid-cols-1 gap-3 sm:grid-cols-2">
    <Labeled :label="t('netc.acl.allow')" :hint="t('netc.acl.allowHint')" :error="allowError">
      <TagsInput :model-value="v.allow ?? []" cidr :disabled="disabled" @update:model-value="(x) => set('allow', x)" />
    </Labeled>
    <Labeled :label="t('netc.acl.deny')" :hint="t('netc.acl.denyHint')">
      <TagsInput :model-value="v.deny ?? []" cidr :disabled="disabled" @update:model-value="(x) => set('deny', x)" />
    </Labeled>
  </div>
</template>
