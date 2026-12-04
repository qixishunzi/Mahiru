<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import type { HealthCheckSpec, LBParams, LBPolicy, ResourceRow } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import HealthCheckEditor from '@/components/network/HealthCheckEditor.vue'
import LbParamsEditor from '@/components/network/LbParamsEditor.vue'
import type { ResourceOverrides } from '@/components/resource/types'

// Reusable load balancing / high availability policies (NETWORK.md) that
// forward chain edges name: strategy, hysteresis / cooldown / drain
// parameters and the health check. (A server's Xray balancers are its
// outbound groups: 服务器 → 路由 → 负载均衡.)

defineProps<{ embedded?: boolean }>()
const { t } = useI18n()
const asPolicy = (r: ResourceRow) => r as unknown as LBPolicy

function healthSummary(hc: HealthCheckSpec | null | undefined): string {
  if (!hc?.enabled) return t('lbp.noHealthCheck')
  const parts = [enumLabel(hc.kind || 'tcp')]
  if (hc.interval_sec) parts.push(t('lbp.every', { n: hc.interval_sec }))
  if (hc.rise || hc.fall) parts.push(`${hc.rise ?? '—'}/${hc.fall ?? '—'}`)
  return parts.join(' · ')
}

const overrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 620,
  defaults: () => ({
    strategy: 'round_robin',
    params: {},
    health_check: { enabled: true, kind: 'tcp', interval_sec: 10, timeout_ms: 3000, rise: 2, fall: 3 },
  }),
  columns: { strategy: { render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.strategy ?? ''))) } },
  extraColumns: [
    {
      key: 'health',
      title: t('fields.health_check'),
      after: 'strategy',
      render: (row) => h('span', { class: 'text-[12.5px] text-ink-2' }, healthSummary(asPolicy(row).health_check)),
    },
  ],
  form: {
    strategy: { help: t('lbp.strategyHint') },
    params: {
      label: t('fields.lb_params'),
      render: (c) =>
        h(LbParamsEditor, {
          modelValue: (c.model.params as LBParams | null) ?? null,
          strategy: String(c.model.strategy ?? ''),
          'onUpdate:modelValue': (v: LBParams) => {
            c.model.params = v
          },
        }),
    },
    health_check: {
      label: t('fields.health_check'),
      render: (c) =>
        h(HealthCheckEditor, {
          modelValue: (c.model.health_check as HealthCheckSpec | null) ?? null,
          'onUpdate:modelValue': (v: HealthCheckSpec) => {
            c.model.health_check = v
          },
        }),
    },
  },
}))
</script>

<template>
  <ResourcePage
    resource="lb-policies"
    :title="embedded ? undefined : t('nav.items.loadBalance')"
    :embedded="embedded"
    :overrides="overrides"
  />
</template>
