<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NSelect, NTag } from 'naive-ui'
import { QrCode, RefreshCw } from '@lucide/vue'
import type { ClientCapability, Subscription } from '@/api/types'
import { billingApi, type RotatedToken, type SubscriptionPreviewResult } from '@/api/billing'
import { useCapabilityStore } from '@/stores/capabilities'
import { useAuthStore } from '@/stores/auth'
import { useAsync } from '@/composables/useAsync'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import CopyText from '@/components/common/CopyText.vue'
import QrCodeDialog from '@/components/common/QrCodeDialog.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import { DOCUMENTED_FORMATS, clientUrl, currentTokenLinks, linksFrom, tokenState } from './subscriptionUrl'
import AppDialog from '@/components/common/AppDialog.vue'

const props = defineProps<{ show: boolean; subscription: Subscription | null }>()
const emit = defineEmits<{ 'update:show': [boolean] }>()
const { t } = useI18n()
const caps = useCapabilityStore()
const auth = useAuthStore()
const { isMobile } = useBreakpoint()

const subId = computed(() => props.subscription?.id ?? '')
const canWrite = computed(() => auth.can('subscriptions:write'))

// --- tokens -----------------------------------------------------------------
const tokens = useAsync((signal) => (subId.value ? billingApi.subscriptionTokens(subId.value, signal) : Promise.resolve([])), {
  immediate: false,
})
const issued = ref<RotatedToken | null>(null)
const rotating = ref(false)

async function rotate() {
  if (!subId.value) return
  if (!(await confirmDialog({ content: t('sub.rotateConfirm'), danger: true }))) return
  rotating.value = true
  try {
    issued.value = await billingApi.rotateSubscriptionToken(subId.value)
    feedback.success(t('sub.rotated'))
    void tokens.run()
  } catch (e) {
    reportError(e)
  } finally {
    rotating.value = false
  }
}

// --- clients ----------------------------------------------------------------
const clients = shallowRef<{ id: string; name: string; format: string }[]>([])
const clientsFallback = ref(false)

async function loadClients() {
  try {
    const list: ClientCapability[] = await caps.loadClients()
    clients.value = list.map((c) => ({ id: c.id, name: c.name || c.id, format: c.format }))
    clientsFallback.value = false
  } catch {
    clients.value = DOCUMENTED_FORMATS.map((f) => ({ id: f, name: f, format: f }))
    clientsFallback.value = true
  }
}

const base = computed(() => {
  const fromRotation = issued.value ? linksFrom(issued.value) : null
  return fromRotation ?? currentTokenLinks(tokens.data.value ?? [])
})

const qr = ref<{ text: string; title: string } | null>(null)

// --- preview ----------------------------------------------------------------
const previewFormat = ref<string | null>(null)
const preview = shallowRef<SubscriptionPreviewResult | null>(null)
const previewError = shallowRef<unknown>(null)
const previewing = ref(false)

async function runPreview() {
  if (!subId.value || !previewFormat.value) return
  previewing.value = true
  previewError.value = null
  try {
    preview.value = await billingApi.subscriptionPreview(subId.value, previewFormat.value)
  } catch (e) {
    preview.value = null
    previewError.value = e
  } finally {
    previewing.value = false
  }
}

const filtered = computed(() =>
  (preview.value?.filtered ?? []).map((f) => {
    const node = f.node
    if (typeof node === 'string') return { id: '', name: node, reason: f.reason }
    return { id: node?.id ?? '', name: node?.name ?? node?.id ?? '—', reason: f.reason }
  }),
)

watch(
  () => [props.show, subId.value] as const,
  ([s]) => {
    if (!s || !subId.value) return
    issued.value = null
    preview.value = null
    previewError.value = null
    void tokens.run()
    void loadClients().then(() => {
      if (!previewFormat.value) previewFormat.value = clients.value[0]?.id ?? null
    })
  },
  { immediate: true },
)

const title = computed(() => t('sub.drawerTitle', { name: props.subscription?.name || props.subscription?.id || '' }))
const ownerResource = computed(() => {
  const k = props.subscription?.owner_kind
  return k === 'user' ? 'users' : k === 'plan' ? 'plans' : k === 'admin' ? 'admins' : null
})
</script>

<template>
  <AppDialog :show="show" :width="isMobile ? '100%' : 680" :title="title" @update:show="emit('update:show', $event)">
    <template v-if="subscription">
      <dl class="m-kv mb-5">
        <dt>{{ t('sub.owner') }}</dt>
        <dd>
          <span class="text-ink-3">{{ subscription.owner_kind }} · </span>
          <RefLink v-if="ownerResource" :id="subscription.owner_id" :resource="ownerResource" />
          <span v-else class="mono">{{ subscription.owner_id }}</span>
        </dd>
        <dt>{{ t('fields.status') }}</dt>
        <dd><StatusTag :value="subscription.enabled ? 'active' : 'disabled'" /></dd>
        <dt>{{ t('fields.entitlement_ids') }}</dt>
        <dd>
          <template v-if="!(subscription.entitlement_ids ?? []).length">{{ t('sub.entitlementsAll') }}</template>
          <span v-else class="mono text-[12px]">{{ (subscription.entitlement_ids ?? []).join(', ') }}</span>
        </dd>
        <template v-if="subscription.custom_domain">
          <dt>{{ t('fields.custom_domain') }}</dt>
          <dd class="mono">{{ subscription.custom_domain }}</dd>
        </template>
      </dl>

      <!-- tokens -->
      <section class="mb-6">
        <div class="mb-2 flex items-center justify-between gap-2">
          <div>
            <h3 class="m-0 text-[14px] font-semibold">{{ t('sub.tokens') }}</h3>
          </div>
          <NButton v-if="canWrite" size="small" secondary :loading="rotating" @click="rotate">
            <template #icon><RefreshCw :size="14" /></template>
            {{ t('sub.rotate') }}
          </NButton>
        </div>
        <NAlert v-if="issued" type="success" :title="t('sub.newToken')" class="mb-3">
          <div class="flex flex-col gap-1.5 text-[12.5px]">
            <span class="text-ink-2">{{ t('sub.newTokenHint') }}</span>
            <CopyText :text="issued.url" />
            <div v-if="issued.short_url" class="flex items-center gap-2">
              <span class="text-ink-3">{{ t('sub.shortUrl') }}</span>
              <CopyText :text="issued.short_url" />
            </div>
          </div>
        </NAlert>
        <AsyncState
          :loading="tokens.loading.value && !tokens.data.value"
          :error="tokens.error.value"
          :empty="!tokens.loading.value && !(tokens.data.value ?? []).length"
          :empty-title="t('sub.noTokens')"
          empty-hint=""
          :path="`/api/v1/admin/subscriptions/${subId}/tokens`"
          compact
          @retry="tokens.run"
        >
          <ul class="m-0 flex list-none flex-col gap-2 p-0">
            <li v-for="tk in tokens.data.value ?? []" :key="tk.id" class="rounded-md border border-line px-3 py-2 text-[12.5px]">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex items-center gap-2">
                  <StatusTag
                    :value="tokenState(tk) === 'active' ? 'active' : tokenState(tk) === 'revoked' ? 'revoked' : 'expired'"
                    :label="t(`sub.token.${tokenState(tk)}`)"
                  />
                  <span v-if="tk.short_code" class="mono text-ink-2">{{ t('sub.token.code') }} {{ tk.short_code }}</span>
                </div>
                <span class="num text-ink-3">{{ t('sub.token.accesses', { n: tk.access_count }) }}</span>
              </div>
              <div class="mt-1.5 grid grid-cols-1 gap-x-4 gap-y-0.5 text-ink-3 sm:grid-cols-2">
                <span>{{ t('fields.created_at') }} · <TimeText :value="tk.created_at" /></span>
                <span>{{ t('fields.last_access_at') }} · <TimeText :value="tk.last_access_at" /></span>
                <span v-if="tk.expires_at">{{ t('fields.expires_at') }} · <TimeText :value="tk.expires_at" mode="date" /></span>
                <span v-if="tk.last_ip" class="mono">{{ tk.last_ip }}</span>
                <span v-if="tk.last_ua" class="truncate sm:col-span-2" :title="tk.last_ua">{{ tk.last_ua }}</span>
              </div>
            </li>
          </ul>
        </AsyncState>
      </section>

      <!-- per client urls -->
      <section class="mb-6">
        <h3 class="m-0 text-[14px] font-semibold">{{ t('sub.urls') }}</h3>
        <div v-if="!base" class="rounded-md border border-dashed border-line px-3 py-4 text-center text-[12.5px] text-ink-3">
          {{ t('sub.urlUnavailable') }}
        </div>
        <template v-else>
          <p v-if="clientsFallback" class="m-0 mb-2 text-[12px] text-warn">{{ t('sub.clientsUnavailable') }}</p>
          <div class="overflow-hidden rounded-md border border-line">
            <div class="flex items-center gap-2 border-b border-line bg-surface-2 px-3 py-2 text-[12.5px]">
              <span class="w-28 flex-none font-medium">{{ t('sub.autoDetect') }}</span>
              <div class="min-w-0 flex-1"><CopyText :text="base.url" truncate /></div>
              <NButton size="tiny" quaternary :aria-label="t('common.qrCode')" @click="qr = { text: base.url, title: t('sub.autoDetect') }">
                <template #icon><QrCode :size="14" /></template>
              </NButton>
            </div>
            <div v-if="base.short_url" class="flex items-center gap-2 border-b border-line px-3 py-2 text-[12.5px]">
              <span class="w-28 flex-none font-medium">{{ t('sub.shortUrl') }}</span>
              <div class="min-w-0 flex-1"><CopyText :text="base.short_url" truncate /></div>
            </div>
            <div
              v-for="c in clients"
              :key="c.id"
              class="flex items-center gap-2 border-b border-line px-3 py-2 text-[12.5px] last:border-b-0"
            >
              <div class="flex w-28 flex-none flex-col gap-0.5 leading-snug">
                <div class="truncate font-medium">{{ c.name }}</div>
                <div class="mono text-[11px] text-ink-3">{{ c.format }}</div>
              </div>
              <div class="min-w-0 flex-1"><CopyText :text="clientUrl(base, c.id)" truncate /></div>
              <NButton size="tiny" quaternary :aria-label="t('common.qrCode')" @click="qr = { text: clientUrl(base, c.id), title: c.name }">
                <template #icon><QrCode :size="14" /></template>
              </NButton>
            </div>
          </div>
        </template>
      </section>

      <!-- preview -->
      <section>
        <h3 class="m-0 mb-2 text-[14px] font-semibold">{{ t('sub.preview') }}</h3>
        <div class="mb-3 flex flex-wrap items-center gap-2">
          <NSelect
            v-model:value="previewFormat"
            :options="clients.map((c) => ({ label: c.name, value: c.id }))"
            :placeholder="t('sub.previewFormat')"
            style="width: 220px"
          />
          <NButton type="primary" secondary :loading="previewing" :disabled="!previewFormat" @click="runPreview">
            {{ t('sub.previewRun') }}
          </NButton>
        </div>
        <AsyncState
          :loading="previewing && !preview"
          :error="previewError"
          :empty="!preview && !previewing && !previewError"
          :empty-title="t('sub.previewEmpty')"
          empty-hint=""
          :path="`/api/v1/admin/subscriptions/${subId}/preview`"
          compact
          @retry="runPreview"
        >
          <template v-if="preview">
            <div class="mb-2 flex flex-wrap items-center gap-2 text-[12px] text-ink-3">
              <span>{{ t('sub.contentType') }}</span>
              <span class="mono text-ink-2">{{ preview.content_type || '—' }}</span>
            </div>
            <CodeBlock :code="preview.body" max-height="360px" />
            <div v-if="Object.keys(preview.headers ?? {}).length" class="mt-3">
              <div class="m-eyebrow mb-1">{{ t('sub.headers') }}</div>
              <dl class="m-kv">
                <template v-for="(v, k) in preview.headers ?? {}" :key="k">
                  <dt class="mono text-[12px]">{{ k }}</dt>
                  <dd class="mono text-[12px]">{{ v }}</dd>
                </template>
              </dl>
            </div>
            <div v-if="(preview.warnings ?? []).length" class="mt-3">
              <div class="m-eyebrow mb-1">{{ t('sub.warnings') }}</div>
              <ul class="m-0 list-disc pl-5 text-[12.5px] text-warn">
                <li v-for="(w, i) in preview.warnings ?? []" :key="i">{{ w }}</li>
              </ul>
            </div>
            <div class="mt-3">
              <div class="mb-1 flex items-center gap-2">
                <span class="m-eyebrow">{{ t('sub.filtered') }}</span>
                <NTag size="small" :bordered="false">{{ filtered.length }}</NTag>
              </div>
              <p v-if="!filtered.length" class="m-0 text-[12.5px] text-ink-3">{{ t('sub.noFiltered') }}</p>
              <template v-else>
                <p class="m-0 mb-2 text-[12px] text-ink-3">{{ t('sub.filteredHint') }}</p>
                <ul class="m-0 flex list-none flex-col gap-1 p-0">
                  <li v-for="(f, i) in filtered" :key="i" class="flex flex-wrap items-baseline gap-x-3 text-[12.5px]">
                    <RefLink v-if="f.id" :id="f.id" resource="nodes" :label="f.name" />
                    <span v-else class="font-medium">{{ f.name }}</span>
                    <span class="text-ink-3">{{ f.reason }}</span>
                  </li>
                </ul>
              </template>
            </div>
          </template>
        </AsyncState>
      </section>
    </template>

    <QrCodeDialog :show="!!qr" :text="qr?.text ?? ''" :title="qr?.title" @update:show="(v: boolean) => (qr = v ? qr : null)" />
  </AppDialog>
</template>
