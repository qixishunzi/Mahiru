<script setup lang="ts">
import { computed, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useQueryParam } from '@/composables/useQueryParam'
import PageHeader from '@/components/common/PageHeader.vue'
import ViewTabs from '@/components/ops/ViewTabs.vue'
import AuditLogTable from '@/components/ops/AuditLogTable.vue'
import LoginLogTable from '@/components/ops/LoginLogTable.vue'
import PanelLogView from '@/components/ops/PanelLogView.vue'
import AgentLogView from '@/components/ops/AgentLogView.vue'

const { t } = useI18n()
const auth = useAuthStore()

// audit and sign-in logs need audit:read; panel and agent logs need logs:read
const tabs = computed(() => {
  const out: { name: string; label: string }[] = []
  if (auth.can('audit:read')) {
    out.push({ name: 'audit', label: t('logs.tabAudit') })
    out.push({ name: 'login', label: t('logs.tabLogin') })
  }
  if (auth.can('logs:read')) {
    out.push({ name: 'panel', label: t('logs.tabPanel') })
    out.push({ name: 'agent', label: t('logs.tabAgent') })
  }
  return out
})
const first = computed(() => tabs.value[0]?.name ?? 'audit')
const tab = useQueryParam('tab', 'audit')
watchEffect(() => {
  if (tabs.value.length && !tabs.value.some((x) => x.name === tab.value)) tab.value = first.value
})
</script>

<template>
  <div class="flex flex-col">
    <PageHeader :title="t('nav.items.logs')" class="!mb-2.5" />
    <ViewTabs v-model="tab" :tabs="tabs" />
    <AuditLogTable v-if="tab === 'audit'" />
    <LoginLogTable v-else-if="tab === 'login'" />
    <PanelLogView v-else-if="tab === 'panel'" />
    <AgentLogView v-else-if="tab === 'agent'" />
  </div>
</template>
