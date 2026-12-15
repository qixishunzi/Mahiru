<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTag } from 'naive-ui'
import type { User, UserOnline } from '@/api/types'
import { daysUntil, formatBytes } from '@/utils/format'
import MeterBar from '@/components/common/MeterBar.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import AccountAvatar, { adminEntityAvatarUrl } from '@/components/common/AccountAvatar.vue'
import { expiryText } from './userDisplay'
import OnlinePopover from './OnlinePopover.vue'

// One user in the users card view: who, which plans, how much traffic is
// left, this month's usage, whether they are online and how long the plan
// lasts. Clicking opens the user dialog.
const props = defineProps<{ user: User; online?: UserOnline | null }>()
defineEmits<{ open: [] }>()
const { t } = useI18n()

const u = computed(() => props.user)
const avatarSrc = computed(() => adminEntityAvatarUrl('user', u.value.id, u.value.avatar_version))
const plans = computed(() => u.value.plans ?? [])
// an administrator's own account: every node, no limits
const isAdmin = computed(() => !!u.value.admin_id)
const unlimited = computed(() => (u.value.traffic_limit ?? 0) < 0)
const pct = computed(() => {
  const lim = u.value.traffic_limit ?? 0
  return lim > 0 ? ((u.value.traffic_used ?? 0) / lim) * 100 : null
})
const expiry = computed(() => expiryText(daysUntil(u.value.plan_expires_at), t))
</script>

<template>
  <button type="button" class="m-panel flex w-full flex-col gap-3 p-4 text-left transition-colors hover:border-line-strong" @click="$emit('open')">
    <div class="flex items-start gap-3">
      <AccountAvatar :username="u.username" :src="avatarSrc" :size="36" />
      <div class="min-w-0 flex-1">
        <div class="flex items-center justify-between gap-2">
          <span class="flex min-w-0 items-center gap-1.5">
            <span class="truncate text-[14px] font-medium text-ink">{{ u.username }}</span>
            <NTag v-if="isAdmin" class="shrink-0" size="tiny" :bordered="false" type="warning">{{ t('tmon.adminTag') }}</NTag>
            <OnlinePopover v-if="online" :online="online" />
          </span>
          <StatusTag class="shrink-0" :value="u.status" field="status" />
        </div>
        <div class="truncate text-[12.5px] text-ink-3">{{ u.email || t('usr.card.noEmail') }}</div>
        <div v-if="u.remark" class="mt-0.5 truncate text-[12px] text-ink-2" :title="u.remark">{{ u.remark }}</div>
      </div>
    </div>

    <div class="text-[12.5px]">
      <div class="mb-1.5 flex items-center justify-between gap-2">
        <span class="truncate text-ink-2">{{ plans.length ? plans.join(' · ') : isAdmin ? t('usr.card.adminAccess') : t('usr.card.noPlan') }}</span>
        <span v-if="plans.length" class="num shrink-0 text-ink-2">
          {{ formatBytes(u.traffic_used ?? 0) }} / {{ unlimited ? t('usr.card.unlimited') : formatBytes(u.traffic_limit ?? 0) }}
        </span>
      </div>
      <MeterBar v-if="plans.length" :value="unlimited ? null : pct" :show-label="false" />
      <div class="num mt-1.5 text-[12px] text-ink-3">
        {{ t('usr.card.month') }} ↑ {{ formatBytes(u.month_up ?? 0) }} · ↓ {{ formatBytes(u.month_down ?? 0) }}
      </div>
    </div>

    <div class="flex items-center justify-between gap-2 text-[12px] text-ink-3">
      <span v-if="u.plan_expires_at" :class="expiry.tone" :title="u.plan_expires_at">{{ expiry.text }}</span>
      <span v-else-if="plans.length">{{ t('usr.card.noExpiry') }}</span>
      <span v-else />
      <span>{{ t('usr.card.active') }} <TimeText v-if="u.last_active_at" :value="u.last_active_at" /><template v-else>—</template></span>
    </div>
  </button>
</template>

