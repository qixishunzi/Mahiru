<script setup lang="ts">
import { watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { resourceApi } from '@/api/resources'
import { useAsync } from '@/composables/useAsync'
import AsyncState from '@/components/common/AsyncState.vue'
import ReferenceList from './ReferenceList.vue'
import AppDialog from '@/components/common/AppDialog.vue'

const props = defineProps<{ show: boolean; resource: string; id: string | null; label?: string }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()

const state = useAsync((_s) => (props.id ? resourceApi.references(props.resource, props.id) : Promise.resolve([])), { immediate: false })
watch(
  () => [props.show, props.id] as const,
  ([s]) => {
    if (s) void state.run()
  },
  { immediate: true },
)
</script>

<template>
  <AppDialog
    :show="show"
    :width="420"
    :title="t('resource.refsTitle', { label: label ?? id ?? '' })"
    @update:show="emit('update:show', $event)"
  >
    <AsyncState
      :loading="state.loading.value"
      :error="state.error.value"
      :empty="!state.loading.value && !(state.data.value ?? []).length"
      :empty-title="t('common.noReferences')"
      empty-hint=""
      :path="`/${resource}/{id}/references`"
      compact
      @retry="state.run"
    >
      <div class="mb-3 text-[12.5px] text-ink-3">{{ t('common.referencedBy') }}</div>
      <ReferenceList :refs="state.data.value ?? []" @navigate="emit('update:show', false)" />
    </AsyncState>
  </AppDialog>
</template>
