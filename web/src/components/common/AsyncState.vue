<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NSpin } from 'naive-ui'
import { CircleAlert, CloudOff, Inbox, Lock, PlugZap } from '@lucide/vue'
import { isApiError } from '@/api/client'
import { errorMessage } from '@/utils/labels'

const props = withDefaults(
  defineProps<{
    loading?: boolean
    error?: unknown
    empty?: boolean
    emptyTitle?: string
    emptyHint?: string
    /** API path shown in the "not implemented" message. */
    path?: string
    compact?: boolean
    /** Keep content visible while reloading (only show the spinner overlay). */
    overlay?: boolean
  }>(),
  { loading: false, empty: false, compact: false, overlay: false },
)
defineEmits<{ retry: [] }>()
const { t } = useI18n()

const kind = computed(() => {
  const e = props.error
  if (!e) return null
  if (isApiError(e)) {
    if (e.unavailable) return 'unavailable'
    if (e.status === 403) return 'forbidden'
    if (e.isNetwork) return 'network'
  }
  return 'error'
})

const requestId = computed(() => (isApiError(props.error) ? props.error.requestId : null))
const message = computed(() => (props.error ? errorMessage(props.error) : ''))
const pad = computed(() => (props.compact ? 'py-6' : 'py-14'))
</script>

<template>
  <div class="relative">
    <div v-if="loading && (!overlay || (!$slots.default && !empty))" :class="['flex justify-center', pad]">
      <NSpin size="small" />
    </div>
    <div v-else-if="kind" :class="['flex flex-col items-center gap-2 px-4 text-center', pad]">
      <component
        :is="kind === 'unavailable' ? PlugZap : kind === 'forbidden' ? Lock : kind === 'network' ? CloudOff : CircleAlert"
        :size="compact ? 20 : 26"
        :class="kind === 'error' ? 'text-bad' : 'text-ink-3'"
        :stroke-width="1.6"
      />
      <div class="text-[14px] font-medium text-ink">
        {{
          kind === 'unavailable'
            ? t('state.unavailableTitle')
            : kind === 'forbidden'
              ? t('state.forbiddenTitle')
              : kind === 'network'
                ? t('state.networkTitle')
                : t('state.errorTitle')
        }}
      </div>
      <div class="max-w-md text-[12.5px] text-ink-3 m-prewrap">
        <template v-if="kind === 'unavailable'">{{ t('state.unavailableHint', { path: path ?? '' }) }}</template>
        <template v-else-if="kind === 'network'">{{ t('state.networkHint') }}</template>
        <template v-else>{{ message }}</template>
      </div>
      <div v-if="requestId" class="mono text-[11.5px] text-ink-3 select-all">
        {{ t('errors.requestId', { id: requestId }) }}
      </div>
      <NButton v-if="kind !== 'forbidden'" size="small" secondary class="mt-1" @click="$emit('retry')">
        {{ t('common.retry') }}
      </NButton>
    </div>
    <div v-else-if="empty && !loading" :class="['flex flex-col items-center gap-2 px-4 text-center', pad]">
      <slot name="empty">
        <Inbox :size="compact ? 20 : 26" class="text-ink-3" :stroke-width="1.5" />
        <div class="text-[14px] font-medium text-ink">{{ emptyTitle ?? t('state.emptyTitle') }}</div>
        <div v-if="emptyHint" class="max-w-md text-[12.5px] text-ink-3">{{ emptyHint }}</div>
        <slot name="empty-actions" />
      </slot>
    </div>
    <template v-else>
      <slot />
      <div v-if="loading && overlay" class="pointer-events-none absolute inset-0 flex items-start justify-center pt-10">
        <NSpin size="small" />
      </div>
    </template>
  </div>
</template>
