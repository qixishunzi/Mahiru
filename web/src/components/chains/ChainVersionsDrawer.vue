<script setup lang="ts">
import { watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton } from 'naive-ui'
import type { ChainGraph, ResourceVersion } from '@/api/types'
import { chainApi } from '@/api/chains'
import { useAsync } from '@/composables/useAsync'
import AsyncState from '@/components/common/AsyncState.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import { graphStats, parseGraphJson } from './chainModel'
import AppDialog from '@/components/common/AppDialog.vue'

const props = defineProps<{ show: boolean; chainId: string; currentVersion: number; readonly: boolean }>()
const emit = defineEmits<{
  'update:show': [boolean]
  load: [graph: ChainGraph, version: number]
  restore: [version: number]
}>()
const { t } = useI18n()

const state = useAsync((signal) => chainApi.versions(props.chainId, signal), { immediate: false })
watch(
  () => props.show,
  (s) => {
    if (s) void state.run()
  },
  { immediate: true },
)

function graphOf(v: ResourceVersion): ChainGraph | null {
  return v.data ? parseGraphJson(JSON.stringify(v.data)).graph : null
}

function stats(v: ResourceVersion) {
  const g = graphOf(v)
  return g ? graphStats(g) : null
}

function load(v: ResourceVersion) {
  const g = graphOf(v)
  if (g) emit('load', g, v.version)
}
</script>

<template>
  <AppDialog :show="show" :width="420" :title="t('chain.versions.title')" @update:show="emit('update:show', $event)">
      <AsyncState
        :loading="state.loading.value"
        :error="state.error.value"
        :empty="!state.loading.value && !(state.data.value ?? []).length"
        :empty-title="t('chain.versions.empty')"
        empty-hint=""
        :path="`/api/v1/admin/forward-chains/${chainId}/versions`"
        compact
        @retry="state.run"
      >
        <ul class="m-0 flex list-none flex-col gap-2 p-0">
          <li v-for="v in state.data.value ?? []" :key="v.id" class="rounded-md border border-line p-3">
            <div class="flex items-center justify-between gap-2">
              <span class="num text-[14px] font-semibold">v{{ v.version }}</span>
              <span v-if="v.version === currentVersion" class="rounded bg-brand-soft px-1.5 text-[11px] text-brand-ink">{{ t('common.version') }}</span>
              <span class="ml-auto text-[12px] text-ink-3"><TimeText :value="v.created_at" /></span>
            </div>
            <div class="mt-1 flex flex-wrap gap-x-3 text-[12px] text-ink-2">
              <span v-if="stats(v)">
                {{ t('chain.list.layerCounts', { entry: stats(v)!.entry, relay: stats(v)!.relay, exit: stats(v)!.exit }) }}
              </span>
              <span v-if="v.created_by">{{ t('chain.versions.createdBy') }}: <RefLink :id="v.created_by" resource="admins" /></span>
            </div>
            <div v-if="v.note" class="mt-1 text-[12px] text-ink-3">{{ v.note }}</div>
            <div class="mt-2 flex gap-2">
              <NButton size="tiny" secondary :disabled="!graphOf(v)" @click="load(v)">{{ t('chain.versions.openInEditor') }}</NButton>
              <NButton v-if="!readonly && v.version !== currentVersion" size="tiny" secondary type="warning" @click="emit('restore', v.version)">
                {{ t('chain.versions.restore') }}
              </NButton>
            </div>
          </li>
        </ul>
      </AsyncState>
    </AppDialog>
</template>
