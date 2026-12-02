<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NModal, NTabPane, NTabs } from 'naive-ui'
import { chainApi, parseChainPreview } from '@/api/chains'
import type { ForwardTarget } from '@/api/types'
import { useAsync } from '@/composables/useAsync'
import { enumLabel } from '@/utils/labels'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import RefLink from '@/components/common/RefLink.vue'

const props = defineProps<{ show: boolean; chainId: string }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()

const state = useAsync((signal) => chainApi.preview(props.chainId, signal), { immediate: false })
watch(
  () => props.show,
  (s) => {
    if (s) void state.run()
  },
  { immediate: true },
)

const rules = computed(() => parseChainPreview(state.data.value))

function target(x: ForwardTarget): string {
  const addr = x.address ? `${x.address}${x.port ? `:${x.port}` : ''}` : x.node_id || x.server_id || ''
  const w = x.weight && x.weight !== 1 ? ` ×${x.weight}` : ''
  return `${addr}${w}${x.backup ? ` · ${t('chain.node.backup')}` : ''}`
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('chain.preview.title')"
    style="width: min(900px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <AsyncState
      :loading="state.loading.value"
      :error="state.error.value"
      :path="`/api/v1/admin/forward-chains/${chainId}/preview`"
      compact
      @retry="state.run"
    >
      <NTabs v-if="state.data.value !== undefined" type="line" size="small" animated>
        <NTabPane name="rules" :tab="t('chain.preview.title')">
          <div v-if="!rules?.length" class="py-6 text-center text-[12.5px] text-ink-3">{{ t('chain.preview.empty') }}</div>
          <div v-else class="overflow-x-auto">
            <table class="w-full border-collapse text-[12.5px]">
              <thead>
                <tr class="text-left text-ink-3">
                  <th class="border-b border-line px-2 py-1.5 font-medium">{{ t('chain.preview.server') }}</th>
                  <th class="border-b border-line px-2 py-1.5 font-medium">{{ t('chain.preview.layer') }}</th>
                  <th class="border-b border-line px-2 py-1.5 font-medium">{{ t('chain.preview.listen') }}</th>
                  <th class="border-b border-line px-2 py-1.5 font-medium">{{ t('chain.preview.targets') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(r, i) in rules" :key="i" class="align-top">
                  <td class="border-b border-line px-2 py-1.5"><RefLink :id="r.server_id" resource="servers" /></td>
                  <td class="border-b border-line px-2 py-1.5">
                    <span class="mono">{{ r.graph_node_id }}</span>
                    <span v-if="r.entry" class="ml-1 rounded bg-brand-soft px-1 text-[11px] text-brand-ink">{{ t('chain.preview.entry') }}</span>
                  </td>
                  <td class="num border-b border-line px-2 py-1.5">
                    {{ (r.protocol || 'tcp').toUpperCase() }} :{{ r.listen_port }}
                    <div class="text-[11px] text-ink-3">{{ enumLabel(r.engine) }} · {{ enumLabel(r.strategy) }}</div>
                  </td>
                  <td class="mono border-b border-line px-2 py-1.5 text-[12px]">
                    <div v-for="(x, j) in r.targets" :key="j">{{ target(x) }}</div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </NTabPane>
        <NTabPane name="raw" :tab="t('chain.preview.raw')">
          <CodeBlock :code="state.data.value" max-height="480px" />
        </NTabPane>
      </NTabs>
    </AsyncState>
  </NModal>
</template>
