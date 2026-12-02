<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, type DataTableColumns } from 'naive-ui'
import { QrCode } from '@lucide/vue'
import { usersApi, type UserNodeRow } from '@/api/users'
import { useAuthStore } from '@/stores/auth'
import { useAsync } from '@/composables/useAsync'
import { useBreakpoint } from '@/composables/useBreakpoint'
import AsyncState from '@/components/common/AsyncState.vue'
import CopyText from '@/components/common/CopyText.vue'
import QrCodeDialog from '@/components/common/QrCodeDialog.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import { formatLatency } from '@/utils/format'

// Credentials and share links of one user (GET /users/{id}/nodes, needs users:credentials).
const props = defineProps<{ userId: string }>()
const { t } = useI18n()
const auth = useAuthStore()
const { isMobile } = useBreakpoint()
const allowed = computed(() => auth.can('users:credentials'))

const state = useAsync((signal) => (allowed.value ? usersApi.nodes(props.userId, signal) : Promise.resolve([])), {
  immediate: allowed.value,
})

const qr = ref<{ text: string; title: string } | null>(null)

const columns = computed<DataTableColumns<UserNodeRow>>(() => [
  {
    key: 'node',
    title: t('fields.node_id'),
    minWidth: 180,
    render: (r) =>
      r.node
        ? h('div', { class: 'flex flex-col' }, [
            h(RefLink, { resource: 'nodes', id: r.node.id, label: r.node.name }),
            h('span', { class: 'text-[11.5px] text-ink-3' }, [r.node.region, r.node.country_code].filter(Boolean).join(' · ') || '—'),
          ])
        : h('span', { class: 'text-ink-3' }, '—'),
  },
  {
    key: 'health',
    title: t('fields.health'),
    width: 120,
    render: (r) =>
      r.node
        ? h('div', { class: 'flex flex-col gap-0.5' }, [
            h(StatusTag, { value: r.node.maintenance ? 'maintenance' : r.node.health || 'unknown', field: 'health' }),
            r.node.latency_ms ? h('span', { class: 'num text-[11.5px] text-ink-3' }, formatLatency(r.node.latency_ms)) : null,
          ])
        : null,
  },
  {
    key: 'share_uri',
    title: t('usr.nodes.shareUri'),
    minWidth: 260,
    render: (r) => {
      if (r.share_uri) {
        return h('div', { class: 'flex min-w-0 items-center gap-1' }, [
          h('div', { class: 'min-w-0 max-w-[340px]' }, [h(CopyText, { text: r.share_uri, truncate: true })]),
          h(
            NButton,
            {
              size: 'tiny',
              quaternary: true,
              'aria-label': t('common.qrCode'),
              onClick: () => (qr.value = { text: r.share_uri, title: r.node?.name ?? '' }),
            },
            { icon: () => h(QrCode, { size: 14 }) },
          ),
        ])
      }
      return h('span', { class: r.error ? 'text-[12px] text-bad' : 'text-ink-3', title: r.error }, r.error || '—')
    },
  },
])
</script>

<template>
  <div>
    <div v-if="!allowed" class="m-panel px-4 py-10 text-center text-[13px] text-ink-3">
      {{ t('usr.nodes.noPerm', { perm: 'users:credentials' }) }}
    </div>
    <div v-else class="m-panel overflow-hidden">
      <AsyncState
        :loading="state.loading.value"
        :error="state.error.value"
        :empty="!state.loading.value && !(state.data.value ?? []).length"
        :empty-title="t('usr.nodes.empty')"
        :path="`/api/v1/admin/users/${userId}/nodes`"
        compact
        @retry="state.run"
      >
        <!-- phones: one card per node -->
        <ul v-if="isMobile" class="m-0 list-none divide-y divide-line p-0">
          <li v-for="r in state.data.value ?? []" :key="r.node?.id ?? r.identity" class="flex flex-col gap-1.5 px-4 py-3">
            <div class="flex min-w-0 items-center gap-2">
              <RefLink v-if="r.node" :id="r.node.id" resource="nodes" :label="r.node.name" class="min-w-0 flex-1 truncate font-medium" />
              <span v-else class="flex-1 text-ink-3">—</span>
              <template v-if="r.node">
                <span v-if="r.node.latency_ms" class="num flex-none text-[11.5px] text-ink-3">{{ formatLatency(r.node.latency_ms) }}</span>
                <StatusTag :value="r.node.maintenance ? 'maintenance' : r.node.health || 'unknown'" field="health" class="flex-none" />
              </template>
            </div>
            <div v-if="r.share_uri" class="flex min-w-0 items-center gap-1">
              <div class="min-w-0 flex-1"><CopyText :text="r.share_uri" truncate /></div>
              <NButton size="small" quaternary :aria-label="t('common.qrCode')" @click="qr = { text: r.share_uri, title: r.node?.name ?? '' }">
                <template #icon><QrCode :size="16" /></template>
              </NButton>
            </div>
            <span v-else :class="r.error ? 'text-[12px] text-bad' : 'text-ink-3'">{{ r.error || '—' }}</span>
          </li>
        </ul>
        <NDataTable
          v-else
          size="small"
          :bordered="false"
          :columns="columns"
          :data="state.data.value ?? []"
          :row-key="(r: UserNodeRow) => r.node?.id ?? r.identity"
          :scroll-x="900"
          table-layout="fixed"
        />
      </AsyncState>
    </div>
    <QrCodeDialog
      :show="!!qr"
      :text="qr?.text ?? ''"
      :title="qr?.title"
      @update:show="(v: boolean) => (qr = v ? qr : null)"
    />
  </div>
</template>
