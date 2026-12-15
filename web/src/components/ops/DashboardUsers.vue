<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { User, UserStats } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { usersApi } from '@/api/users'
import { useAsync, usePolling } from '@/composables/useAsync'
import { daysUntil, formatBytes } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import MeterBar from '@/components/common/MeterBar.vue'
import OnlinePopover from '@/components/users/OnlinePopover.vue'
import { expiryText } from '@/components/users/userDisplay'

// 概览 · 用户: every user's traffic and whether they are online now (online
// first, then by this month's traffic), like miaomiaowux's user overview.
const { t } = useI18n()
const users = useAsync((signal) => resourceApi.list<User>('users', { page_size: 100 }, signal), { keepData: true })
const stats = useAsync<UserStats | null>(() => usersApi.stats().catch(() => null), { keepData: true })
// refresh alongside the dashboard summary (live rates stream over SSE)
usePolling(() => {
  void stats.reload()
  void users.reload()
}, 15000)

const rows = computed(() => {
  const online = stats.data.value?.online_users ?? {}
  // traffic the servers counted but did not book yet: added to this month's
  // raw figures so they move live (the quota stays the billed figure)
  const pending = stats.data.value?.pending ?? {}
  return (users.data.value?.items ?? [])
    .map((u) => {
      const p = pending[u.id]
      const up = (u.month_up ?? 0) + (p?.up ?? 0)
      const down = (u.month_down ?? 0) + (p?.down ?? 0)
      return { u, online: online[u.id] ?? null, up, down, used: u.traffic_used ?? 0, month: up + down }
    })
    .sort((a, b) => Number(!!b.online) - Number(!!a.online) || b.month - a.month || a.u.username.localeCompare(b.u.username))
})
const onlineCount = computed(() => rows.value.filter((r) => r.online).length)
function quota(u: User, used: number) {
  const lim = u.traffic_limit ?? 0
  return { unlimited: lim < 0, pct: lim > 0 ? (used / lim) * 100 : null, lim }
}
</script>

<template>
  <section class="m-panel min-w-0 p-5">
    <div class="mb-1 flex items-baseline justify-between gap-2">
      <h2 class="m-0 text-[14px] font-semibold">{{ t('dash.usersTitle') }}</h2>
      <span class="text-[12.5px] text-ink-3">{{ t('dash.usersOnline', { n: onlineCount, total: rows.length }) }}</span>
    </div>
    <AsyncState
      :loading="users.loading.value && !users.data.value"
      :error="users.data.value ? null : users.error.value"
      :empty="!!users.data.value && !rows.length"
      empty-hint=""
      path="/api/v1/admin/users"
      compact
      @retry="users.run"
    >
      <ul class="m-0 max-h-[460px] list-none divide-y divide-line overflow-y-auto p-0">
        <li v-for="r in rows" :key="r.u.id" class="py-3">
          <div class="flex items-center gap-2">
            <RouterLink :to="{ name: 'users', query: { user: r.u.id } }" class="m-link min-w-0 truncate text-[13.5px] font-medium">{{ r.u.username }}</RouterLink>
            <OnlinePopover v-if="r.online" :online="r.online" />
            <span v-if="(r.u.plans ?? []).length" class="truncate rounded bg-surface-2 px-1.5 text-[11.5px] text-ink-2">{{ (r.u.plans ?? []).join(' · ') }}</span>
            <span v-if="r.u.plan_expires_at" class="ml-auto flex-none text-[12px]" :class="expiryText(daysUntil(r.u.plan_expires_at), t).tone">
              {{ expiryText(daysUntil(r.u.plan_expires_at), t).text }}
            </span>
          </div>
          <div v-if="(r.u.plans ?? []).length" class="mt-1.5 flex items-center gap-3">
            <MeterBar class="min-w-0 flex-1" :value="quota(r.u, r.used).unlimited ? null : quota(r.u, r.used).pct" :show-label="false" />
            <span class="num flex-none text-[12px] text-ink-2">
              {{ formatBytes(r.used) }} / {{ quota(r.u, r.used).unlimited ? t('usr.card.unlimited') : formatBytes(quota(r.u, r.used).lim) }}
            </span>
          </div>
          <div class="num mt-1 text-[12px] text-ink-3">
            {{ t('usr.card.month') }} ↑ {{ formatBytes(r.up) }} · ↓ {{ formatBytes(r.down) }}
          </div>
        </li>
      </ul>
    </AsyncState>
  </section>
</template>
