<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NSpin } from 'naive-ui'
import { RefreshCw, Terminal } from '@lucide/vue'
import type { RegistrationTokenResult } from '@/api/types'
import { serverApi } from '@/api/ops'
import { isApiError } from '@/api/client'
import { errorMessage } from '@/utils/labels'
import CodeBlock from '@/components/common/CodeBlock.vue'
import { formatCountdown, secondsLeft } from '@/components/ops/metrics'

// One-time agent registration token and the install command built from it
// (POST /servers/{id}/registration-token). Tokens are only generated on
// demand (`auto` or the button), because each call issues a new one.
const props = withDefaults(defineProps<{ serverId: string | null; auto?: boolean }>(), { auto: false })
const emit = defineEmits<{ navigate: [] }>()
const { t } = useI18n()

const result = shallowRef<RegistrationTokenResult | null>(null)
const loading = ref(false)
const error = shallowRef<unknown>(null)
const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | null = null

function stopTimer() {
  if (timer) clearInterval(timer)
  timer = null
}
onBeforeUnmount(stopTimer)

async function generate() {
  if (!props.serverId) return
  loading.value = true
  error.value = null
  try {
    result.value = await serverApi.registrationToken(props.serverId)
    now.value = Date.now()
    stopTimer()
    timer = setInterval(() => (now.value = Date.now()), 1000)
  } catch (e) {
    result.value = null
    error.value = e
  } finally {
    loading.value = false
  }
}

watch(
  () => props.serverId,
  (id) => {
    result.value = null
    error.value = null
    stopTimer()
    if (id && props.auto) void generate()
  },
  { immediate: true },
)

const left = computed(() => (result.value ? secondsLeft(result.value.expires_at, now.value) : 0))
const expired = computed(() => !!result.value && left.value <= 0)
const needsUrl = computed(() => isApiError(error.value) && error.value.status === 400 && /public url|agent url/i.test(error.value.message))

defineExpose({ generate })
</script>

<template>
  <div class="flex flex-col gap-3">
    <div v-if="loading" class="flex items-center gap-2 py-4 text-[13px] text-ink-3">
      <NSpin :size="16" />
      {{ t('srv.generating') }}
    </div>
    <NAlert v-else-if="error" type="error" :title="t('srv.tokenFailed')" :show-icon="false">
      <div class="text-[13px]">{{ needsUrl ? t('srv.needPublicUrl') : errorMessage(error) }}</div>
      <RouterLink v-if="needsUrl" :to="{ name: 'settings' }" class="m-link mt-2 inline-block text-[13px]" @click="emit('navigate')">
        {{ t('srv.openSettings') }}
      </RouterLink>
    </NAlert>
    <template v-else-if="result">
      <CodeBlock :code="result.install_command" wrap max-height="200px" />
      <span class="text-[12.5px]" :class="expired ? 'text-bad' : 'text-ink-3'">
        {{ expired ? t('srv.tokenExpired') : t('srv.expiresIn', { time: formatCountdown(left) }) }}
      </span>
    </template>
    <div>
      <NButton :loading="loading" :type="result ? 'default' : 'primary'" @click="generate">
        <template #icon>
          <RefreshCw v-if="result" :size="14" />
          <Terminal v-else :size="14" />
        </template>
        {{ result ? t('srv.regenerate') : t('srv.generateCommand') }}
      </NButton>
    </div>
  </div>
</template>
