<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { SubscriptionTemplate } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { templateApi, type FileFormatInfo } from '@/api/templates'
import TemplateChoiceFields from './TemplateChoiceFields.vue'

// The templates of a subscription an administrator edits: every template
// that is not a user's own, plus the owner's own when it is a user's.
const props = defineProps<{ modelValue: Record<string, string> | null; ownerUserId?: string | null }>()
const emit = defineEmits<{ 'update:modelValue': [Record<string, string>] }>()

const formats = ref<FileFormatInfo[]>([])
const all = ref<SubscriptionTemplate[]>([])
onMounted(async () => {
  const [f, list] = await Promise.all([
    templateApi.formats().catch(() => []),
    resourceApi.all<SubscriptionTemplate>('subscription-templates').catch(() => []),
  ])
  formats.value = f
  all.value = list
})
const templates = computed(() =>
  all.value
    .filter((x) => x.kind === 'file' && (!x.owner_user_id || x.owner_user_id === props.ownerUserId))
    .map((x) => ({ id: x.id, name: x.name, format: x.format, mine: !!x.owner_user_id })),
)
const choice = computed({
  get: () => props.modelValue ?? {},
  set: (v: Record<string, string>) => emit('update:modelValue', v),
})
</script>

<template>
  <TemplateChoiceFields v-model="choice" :formats="formats" :templates="templates" />
</template>
