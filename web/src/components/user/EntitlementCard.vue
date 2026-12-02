<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UserEntitlementView } from '@/api/types'
import { daysUntil, formatBytes, formatDate, parseDate } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import StatusTag from '@/components/common/StatusTag.vue'
import MeterBar from '@/components/common/MeterBar.vue'

const props = defineProps<{ ent: UserEntitlementView }>()
const { t } = useI18n()

const used = computed(() => (props.ent.used_up ?? 0) + (props.ent.used_down ?? 0))
const limit = computed(() => props.ent.traffic_limit ?? 0)
const remaining = computed(() => {
  if (props.ent.unlimited) return -1
  if (typeof props.ent.remaining === 'number') return props.ent.remaining
  return Math.max(0, limit.value - used.value)
})
const pct = computed(() => (props.ent.unlimited || !limit.value ? 0 : Math.min(100, (used.value / limit.value) * 100)))
const days = computed(() => daysUntil(props.ent.expires_at))
const pending = computed(() => {
  const s = parseDate(props.ent.starts_at)
  return !!s && s.getTime() > Date.now()
})
const notUsable = computed(() => props.ent.usable === false && props.ent.status === 'active' && !pending.value)

const resetText = computed(() => {
  const r = props.ent.reset
  if (!r?.kind) return ''
  return enumLabel(r.kind)
})
</script>

<template>
  <article class="m-panel flex flex-col gap-4 p-5">
    <header class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <h3 class="m-0 truncate text-[15.5px] font-semibold text-ink">{{ ent.plan_name || ent.plan_id }}</h3>
        <div v-if="pending" class="mt-0.5 text-[12px] text-ink-3">{{ t('uc.ent.pendingStart', { date: formatDate(ent.starts_at) }) }}</div>
      </div>
      <StatusTag v-if="notUsable" value="warning" :label="t('uc.ent.notUsable')" />
      <StatusTag v-else :value="ent.status" />
    </header>

    <div>
      <template v-if="ent.unlimited">
        <div class="flex items-baseline justify-between">
          <span class="text-[13px] text-ink-2">{{ t('uc.ent.unlimited') }}</span>
          <span class="num text-[13px] text-ink-3">{{ t('uc.ent.used') }} {{ formatBytes(used) }}</span>
        </div>
      </template>
      <template v-else>
        <div class="mb-1.5 flex items-baseline justify-between gap-2">
          <span class="num text-[20px] font-semibold tracking-tight text-ink">{{ formatBytes(remaining) }}</span>
          <span class="num text-[12px] text-ink-3">{{ formatBytes(used) }} / {{ formatBytes(limit) }}</span>
        </div>
        <MeterBar :value="pct" :show-label="false" />
        <div class="mt-1 text-[12px] text-ink-3">{{ t('uc.ent.remaining') }}</div>
      </template>
    </div>

    <dl class="m-kv !grid-cols-[minmax(84px,max-content)_1fr]">
      <dt>{{ t('uc.ent.expires') }}</dt>
      <dd>
        <template v-if="!ent.expires_at">{{ t('uc.overview.noExpiry') }}</template>
        <template v-else>
          <span class="num">{{ formatDate(ent.expires_at) }}</span>
          <span v-if="days !== null" class="ml-1.5 text-[12px]" :class="days < 0 ? 'text-bad' : days <= 7 ? 'text-warn' : 'text-ink-3'">
            {{ days < 0 ? t('uc.overview.expiredDays', { n: -days }) : t('uc.overview.daysLeft', { n: days }) }}
          </span>
        </template>
      </dd>
      <template v-if="ent.next_reset_at">
        <dt>{{ t('uc.ent.nextReset') }}</dt>
        <dd class="num">{{ formatDate(ent.next_reset_at) }}</dd>
      </template>
      <template v-if="resetText">
        <dt>{{ t('uc.ent.resetPolicy') }}</dt>
        <dd>{{ resetText }}</dd>
      </template>
    </dl>
  </article>
</template>
