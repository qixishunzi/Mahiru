<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ForwardACL } from '@/api/types'
import TagsInput from '@/components/resource/TagsInput.vue'

// Source address allow / deny lists (ForwardACL).
const props = withDefaults(defineProps<{ modelValue: ForwardACL | null | undefined; disabled?: boolean }>(), {
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [ForwardACL] }>()
const { t } = useI18n()

const acl = computed<ForwardACL>(() => props.modelValue ?? {})

function set(key: 'allow' | 'deny', v: string[]) {
  const next: ForwardACL = { ...acl.value }
  if (v.length) next[key] = v
  else delete next[key]
  emit('update:modelValue', next)
}
</script>

<template>
  <div class="grid w-full grid-cols-1 gap-3 sm:grid-cols-2">
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('ngx.aclAllow') }}</span>
      <TagsInput cidr :model-value="acl.allow ?? []" :disabled="disabled" @update:model-value="(v) => set('allow', v)" />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('ngx.aclDeny') }}</span>
      <TagsInput cidr :model-value="acl.deny ?? []" :disabled="disabled" @update:model-value="(v) => set('deny', v)" />
    </div>
  </div>
</template>
