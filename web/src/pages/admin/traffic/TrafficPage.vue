<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NRadioButton, NRadioGroup } from 'naive-ui'
import type { DayRange, UserPeriod } from '@/api/report'
import { useQueryParam } from '@/composables/useQueryParam'
import PageHeader from '@/components/common/PageHeader.vue'
import TrafficServers from '@/components/traffic/TrafficServers.vue'
import TrafficUser from '@/components/traffic/TrafficUser.vue'
import TrafficNode from '@/components/traffic/TrafficNode.vue'
import TrafficIps from '@/components/traffic/TrafficIps.vue'
import { presetRange } from '@/components/traffic/report'

// 流量统计, laid out like miaomiaowux's 流量明细: 按服务器 (what each
// server's network moved), 按用户 (one user over a plan period, with the
// ledger), 按节点, 连接IP. The tab and the chosen user / node stay in the URL.
const { t } = useI18n()
const TABS = ['servers', 'user', 'node', 'ips'] as const
type Tab = (typeof TABS)[number]
const tabParam = useQueryParam('view', 'servers')
const tab = computed<Tab>({
  get: () => ((TABS as readonly string[]).includes(tabParam.value) ? (tabParam.value as Tab) : 'servers'),
  set: (v) => (tabParam.value = v),
})
const userId = useQueryParam('user', '')
const nodeId = useQueryParam('node', '')
// the user tabs share one period
const period = ref<UserPeriod>('current')
const userRange = ref<DayRange>(presetRange('30d'))
</script>

<template>
  <div>
    <PageHeader :title="t('nav.items.traffic')" />
    <div class="mb-4">
      <NRadioGroup v-model:value="tab" size="small" class="flex-none">
        <NRadioButton v-for="v in TABS" :key="v" :value="v">{{ t(`rpt.tab.${v}`) }}</NRadioButton>
      </NRadioGroup>
    </div>
    <TrafficServers v-if="tab === 'servers'" />
    <TrafficUser v-else-if="tab === 'user'" v-model:user-id="userId" v-model:period="period" v-model:range="userRange" />
    <TrafficNode v-else-if="tab === 'node'" v-model:node-id="nodeId" />
    <TrafficIps v-else v-model:user-id="userId" v-model:period="period" v-model:range="userRange" />
  </div>
</template>
