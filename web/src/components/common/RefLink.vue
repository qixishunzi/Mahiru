<script setup lang="ts">
import { computed, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRefStore } from '@/stores/refs'
import { resourceLink } from '@/router/links'

const props = withDefaults(
  defineProps<{
    resource: string
    id: string | null | undefined
    /** Known label (skips the lookup). */
    label?: string
    link?: boolean
  }>(),
  { link: true },
)

const { t } = useI18n()
const refs = useRefStore()
watchEffect(() => {
  if (props.id && !props.label) refs.request(props.resource, [props.id])
})
const entry = computed(() => (props.id ? refs.entry(props.resource, props.id) : undefined))
// objects are shown by name only; ids never reach the screen
const named = (l: string | undefined) => (l && l !== props.id ? l : '')
const text = computed(() => props.label || named(entry.value?.label) || (entry.value?.status === 'error' ? t('common.unknown') : '…'))
const missing = computed(() => entry.value?.status === 'missing')
</script>

<template>
  <span v-if="!id" class="text-ink-3">—</span>
  <span v-else-if="missing" class="text-ink-3">{{ t('common.deleted') }}</span>
  <RouterLink v-else-if="link" :to="resourceLink(resource, id)" class="m-link">{{ text }}</RouterLink>
  <span v-else>{{ text }}</span>
</template>
