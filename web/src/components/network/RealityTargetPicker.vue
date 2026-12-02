<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSpin, NTag } from 'naive-ui'
import type { RealityCandidate } from '@/api/types'
import { networkApi } from '@/api/network'
import { errorMessage } from '@/utils/labels'
import AppDialog from '@/components/common/AppDialog.vue'

// "Steal yourself": pick one of your own domains as the REALITY target. The
// panel lists the domains it knows (its own, DNS records, certificates) plus
// any typed in, and the server checks each one (TLS 1.3, HTTP/2, latency).
const props = defineProps<{ show: boolean; serverId: string | null; port: number }>()
const emit = defineEmits<{ 'update:show': [boolean]; pick: [string] }>()
const { t } = useI18n()

const extra = ref('')
const rows = ref<RealityCandidate[] | null>(null)
const loading = ref(false)
const error = ref('')

async function probe() {
  if (!props.serverId) return
  loading.value = true
  error.value = ''
  try {
    const domains = extra.value.split(/[\s,，]+/).map((d) => d.trim()).filter(Boolean)
    rows.value = await networkApi.realityTargets(props.serverId, domains)
  } catch (e) {
    error.value = errorMessage(e)
    rows.value = null
  } finally {
    loading.value = false
  }
}

watch(
  () => props.show,
  (s) => {
    if (s && !rows.value && !loading.value) void probe()
  },
)

function use(c: RealityCandidate) {
  emit('pick', c.domain)
  emit('update:show', false)
}
</script>

<template>
  <AppDialog :show="show" :title="t('reality.title')" :width="600" @update:show="emit('update:show', $event)">
    <div class="flex flex-col gap-3">
      <div class="flex gap-2">
        <NInput v-model:value="extra" :placeholder="t('reality.customPlaceholder')" clearable @keyup.enter="probe" />
        <NButton :loading="loading" :disabled="!serverId" @click="probe">{{ t('reality.probe') }}</NButton>
      </div>
      <div v-if="loading && !rows" class="flex items-center gap-2 py-6 text-[13px] text-ink-3">
        <NSpin size="small" />{{ t('reality.probing') }}
      </div>
      <div v-else-if="error" class="text-[13px] text-bad">{{ error }}</div>
      <div v-else-if="rows && !rows.length" class="py-4 text-[13px] text-ink-3">{{ t('reality.none') }}</div>
      <ul v-else-if="rows" class="m-0 flex list-none flex-col divide-y divide-line rounded-md border border-line p-0">
        <li v-for="c in rows" :key="c.domain" class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5">
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="mono truncate text-[13px]" :class="c.ok ? 'text-ink' : 'text-ink-3'">{{ c.domain }}</span>
              <NTag size="tiny" :bordered="false">{{ t(`reality.source.${c.source}`) }}</NTag>
            </div>
            <div class="mt-0.5 text-[12px]" :class="c.ok ? 'text-ink-3' : 'text-bad'">
              <template v-if="c.ok">
                TLS 1.3 · {{ c.h2 ? 'HTTP/2' : t('reality.noH2') }} · <span class="num">{{ c.latency_ms }} ms</span>
                <span v-if="c.self" class="text-warn"> · {{ port === 443 ? t('reality.selfLoop') : t('reality.self') }}</span>
              </template>
              <template v-else>{{ c.error || t('reality.unusable') }}</template>
            </div>
          </div>
          <NButton size="small" :type="c.ok ? 'primary' : 'default'" secondary :disabled="!c.ok || (c.self && port === 443)" @click="use(c)">
            {{ t('reality.use') }}
          </NButton>
        </li>
      </ul>
    </div>
  </AppDialog>
</template>
