<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NProgress } from 'naive-ui'
import type { Deployment } from '@/api/types'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'

const props = defineProps<{ deployment: Deployment | null }>()
const { t, te } = useI18n()

const stages = computed(() => props.deployment?.stages ?? [])
const done = computed(() => stages.value.filter((s) => s.status === 'applied').length)
const failed = computed(() => stages.value.filter((s) => s.status === 'failed').length)
const pct = computed(() => (stages.value.length ? Math.round((done.value / stages.value.length) * 100) : 0))
const phaseLabel = computed(() => {
  const p = props.deployment?.phase ?? ''
  return p && te(`chain.deploy.phases.${p}`) ? t(`chain.deploy.phases.${p}`) : p
})
</script>

<template>
  <div v-if="!deployment" class="text-[12.5px] text-ink-3">{{ t('chain.deploy.noDeployment') }}</div>
  <div v-else class="flex flex-col gap-2.5">
    <div class="flex flex-wrap items-center gap-2">
      <StatusTag :value="deployment.status" />
      <span class="text-[12.5px] text-ink-2">{{ t('chain.deploy.phase') }}: {{ phaseLabel || '—' }}</span>
      <span class="num text-[12px] text-ink-3">v{{ deployment.version }}</span>
      <span class="ml-auto text-[12px] text-ink-3"><TimeText :value="deployment.created_at" /></span>
    </div>
    <NProgress
      type="line"
      :percentage="pct"
      :show-indicator="false"
      :height="6"
      :status="failed ? 'error' : deployment.status === 'active' ? 'success' : 'default'"
    />
    <div v-if="deployment.error" class="m-prewrap rounded-md bg-bad-soft px-2.5 py-1.5 text-[12px] text-bad">{{ deployment.error }}</div>
    <div class="m-eyebrow">{{ t('chain.deploy.stages') }} · {{ done }}/{{ stages.length }}</div>
    <ul class="m-0 flex list-none flex-col gap-1 p-0">
      <li v-for="s in stages" :key="s.server_id" class="flex items-center gap-2 text-[12.5px]">
        <span class="min-w-0 flex-1 truncate"><RefLink :id="s.server_id" resource="servers" /></span>
        <span class="num text-[11.5px] text-ink-3">{{ t('chain.deploy.revision', { from: s.from_revision, to: s.to_revision }) }}</span>
        <StatusTag :value="s.status" />
      </li>
    </ul>
    <ul v-if="stages.some((s) => s.error)" class="m-0 flex list-none flex-col gap-1 p-0">
      <li v-for="s in stages.filter((x) => x.error)" :key="`e-${s.server_id}`" class="m-prewrap text-[12px] text-bad">
        <RefLink :id="s.server_id" resource="servers" :link="false" />: {{ s.error }}
      </li>
    </ul>
  </div>
</template>
