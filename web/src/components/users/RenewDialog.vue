<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NRadioButton, NRadioGroup } from 'naive-ui'
import { usersApi, type ExpiringEntitlement } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'
import { daysUntil, formatDate } from '@/utils/format'
import AppDialog from '@/components/common/AppDialog.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import { expiryText } from './userDisplay'

// Renewals: plans that end soon (or ended in the last 30 days), soonest
// first, each renewed by 30 / 60 / 90 days with one click. A renewal starts
// from the current end date, or from today when the plan already ended.
const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; renewed: [] }>()
const { t } = useI18n()

const range = ref(7)
const rows = ref<ExpiringEntitlement[]>([])
const loading = ref(false)
const error = ref<unknown>(null)
const busy = ref<string | null>(null)
const done = ref<Record<string, number>>({})

async function load() {
  loading.value = true
  error.value = null
  try {
    rows.value = await usersApi.expiring(range.value)
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}
watch(
  () => [props.show, range.value] as const,
  ([s]) => {
    if (!s) return
    done.value = {}
    void load()
  },
  { immediate: true },
)

const list = computed(() => rows.value.map((r) => ({ ...r, expiry: expiryText(daysUntil(r.expires_at), t) })))

async function renew(id: string, username: string, days: number) {
  busy.value = `${id}:${days}`
  try {
    const e = await usersApi.entitlementAction(id, 'renew', { days })
    // the row stays in the list (with its new end date) until the dialog reopens
    rows.value = rows.value.map((x) =>
      x.entitlement_id === id ? { ...x, expires_at: e?.expires_at ?? x.expires_at, status: e?.status ?? x.status } : x,
    )
    done.value = { ...done.value, [id]: (done.value[id] ?? 0) + days }
    feedback.success(t('usr.renew.done', { user: username, days }))
    emit('renewed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = null
  }
}
</script>

<template>
  <AppDialog :show="show" :width="640" fixed-height :title="t('usr.renew.title')" @update:show="emit('update:show', $event)">
    <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
      <NRadioGroup v-model:value="range" size="small">
        <NRadioButton :value="7">{{ t('usr.renew.within', { n: 7 }) }}</NRadioButton>
        <NRadioButton :value="30">{{ t('usr.renew.within', { n: 30 }) }}</NRadioButton>
        <NRadioButton :value="0">{{ t('usr.renew.lapsed') }}</NRadioButton>
      </NRadioGroup>
    </div>
    <AsyncState
      :loading="loading && !rows.length"
      :error="error"
      :empty="!loading && !error && !rows.length"
      :empty-title="t('usr.renew.empty')"
      empty-hint=""
      path="/api/v1/admin/entitlements/expiring"
      compact
      @retry="load"
    >
      <ul class="m-0 list-none rounded-md border border-line p-0">
        <li
          v-for="r in list"
          :key="r.entitlement_id"
          class="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-line px-3 py-2.5 last:border-b-0"
        >
          <div class="min-w-0 flex-1">
            <div class="truncate text-[13.5px] font-medium">{{ r.username }}</div>
            <div class="flex flex-wrap items-center gap-x-2 text-[12px] text-ink-3">
              <span class="truncate">{{ r.plan_name }}</span>
              <span>·</span>
              <span :class="r.expiry.tone" :title="r.expires_at ?? ''">{{ r.expiry.text }}</span>
              <span class="num">({{ formatDate(r.expires_at) }})</span>
              <span v-if="done[r.entitlement_id]" class="text-ok">{{ t('usr.renew.added', { n: done[r.entitlement_id] }) }}</span>
            </div>
          </div>
          <div class="flex flex-none gap-1.5">
            <NButton
              v-for="d in [30, 60, 90]"
              :key="d"
              size="small"
              :loading="busy === `${r.entitlement_id}:${d}`"
              :disabled="!!busy && busy !== `${r.entitlement_id}:${d}`"
              @click="renew(r.entitlement_id, r.username, d)"
            >
              +{{ d }}
            </NButton>
          </div>
        </li>
      </ul>
    </AsyncState>
  </AppDialog>
</template>
