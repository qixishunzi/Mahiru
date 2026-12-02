<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NRadioButton, NRadioGroup } from 'naive-ui'
import { serverApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'

// What the panel hands this server's agent, as the agent will run it: the
// Xray config.json, the forwarding rules, or the whole bundle. Credentials
// are masked by the panel before they reach the browser.
const props = defineProps<{ serverId: string }>()
const { t } = useI18n()
const state = useAsync((signal) => serverApi.bundlePreview(props.serverId, signal), { keepData: true })
usePolling(() => void state.reload(), 30000)
const warnings = computed(() => state.data.value?.warnings ?? [])

interface Bundle {
  revision?: number
  cores?: { config?: unknown }[] | null
  forward?: unknown[] | null
}
const bundle = computed(() => (state.data.value?.bundle ?? null) as Bundle | null)
const view = ref<'xray' | 'forward' | 'all'>('xray')
const shown = computed(() => {
  const b = bundle.value
  if (!b) return null
  if (view.value === 'xray') return b.cores?.[0]?.config ?? null
  if (view.value === 'forward') return b.forward ?? []
  return b
})
</script>

<template>
  <section class="m-panel p-5">
    <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
      <NRadioGroup v-model:value="view" size="small">
        <NRadioButton value="xray">{{ t('srv.cfgView.xray') }}</NRadioButton>
        <NRadioButton value="forward">{{ t('srv.cfgView.forward') }}</NRadioButton>
        <NRadioButton value="all">{{ t('srv.cfgView.all') }}</NRadioButton>
      </NRadioGroup>
    </div>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :path="`/api/v1/admin/servers/${serverId}/bundle-preview`"
      compact
      @retry="state.run"
    >
      <NAlert v-if="warnings.length" type="warning" :title="t('srv.bundleWarnings')" :show-icon="false" class="mb-3">
        <ul class="m-0 pl-4 text-[12.5px]">
          <li v-for="(w, i) in warnings" :key="i" class="m-prewrap">{{ w }}</li>
        </ul>
      </NAlert>
      <div v-if="view === 'xray' && shown === null" class="rounded-md border border-line px-4 py-6 text-center text-[12.5px] text-ink-3">
        {{ t('srv.cfgView.noXray') }}
      </div>
      <CodeBlock v-else-if="state.data.value" :code="shown" max-height="60vh" />
    </AsyncState>
  </section>
</template>
