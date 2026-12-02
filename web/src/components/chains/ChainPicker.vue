<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NButton, NInput } from 'naive-ui'
import { Plus, Search } from '@lucide/vue'
import type { ForwardChain } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { useAsync } from '@/composables/useAsync'
import { useAuthStore } from '@/stores/auth'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import ChainCreateDialog from './ChainCreateDialog.vue'
import { graphStats } from './chainModel'

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()

const q = ref('')
const createShow = ref(false)
const list = useAsync((signal) =>
  resourceApi.list<ForwardChain>('forward-chains', { q: q.value || undefined, page_size: 60 }, signal).then((r) => r.items),
)

let timer: ReturnType<typeof setTimeout> | null = null
watch(q, () => {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => void list.run(), 300)
})

function open(c: ForwardChain) {
  void router.push({ name: 'chain-editor', params: { id: c.id } })
}
</script>

<template>
  <div>
    <PageHeader :title="t('nav.items.chainEditor')">
      <NButton v-if="auth.can('chains:write')" type="primary" @click="createShow = true">
        <template #icon><Plus :size="16" /></template>
        {{ t('chain.editor.newChain') }}
      </NButton>
    </PageHeader>
    <div class="mb-4 flex items-center gap-2">
      <NInput v-model:value="q" clearable :placeholder="t('chain.editor.search')" style="max-width: 320px">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
    </div>
    <AsyncState
      :loading="list.loading.value && !list.data.value"
      :error="list.error.value"
      :empty="!!list.data.value && !list.data.value.length"
      :empty-title="t('chain.editor.noChains')"
      path="/api/v1/admin/forward-chains"
      @retry="list.run"
    >
      <template #empty-actions>
        <NButton v-if="auth.can('chains:write')" size="small" type="primary" secondary class="mt-2" @click="createShow = true">
          <template #icon><Plus :size="15" /></template>
          {{ t('chain.editor.newChain') }}
        </NButton>
      </template>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
        <button
          v-for="c in list.data.value ?? []"
          :key="c.id"
          type="button"
          class="m-panel flex flex-col gap-2 p-4 text-left transition-colors hover:border-line-strong"
          @click="open(c)"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="truncate text-[14.5px] font-semibold text-ink">{{ c.name }}</span>
            <StatusTag :value="c.status" />
          </div>
          <div class="text-[12.5px] text-ink-2">
            {{ t('chain.list.layerCounts', { entry: graphStats(c.graph).entry, relay: graphStats(c.graph).relay, exit: graphStats(c.graph).exit }) }}
          </div>
          <div class="flex items-center justify-between gap-2 text-[12px] text-ink-3">
            <span class="num">
              {{ t('chain.list.versionCell', { v: c.version }) }} ·
              {{ c.deployed_version ? t('chain.list.deployedCell', { v: c.deployed_version }) : t('chain.list.notDeployed') }}
            </span>
            <TimeText :value="c.updated_at" />
          </div>
          <div v-if="c.entry_domain" class="mono truncate text-[12px] text-ink-3">{{ c.entry_domain }}</div>
        </button>
      </div>
    </AsyncState>
    <ChainCreateDialog v-model:show="createShow" @created="open" />
  </div>
</template>
