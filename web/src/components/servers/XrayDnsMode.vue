<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NRadioButton, NRadioGroup } from 'naive-ui'
import { RefreshCw } from '@lucide/vue'
import { serverApi, taskApi } from '@/api/ops'
import { useAsync } from '@/composables/useAsync'
import { useAuthStore } from '@/stores/auth'
import { feedback, reportError } from '@/services/feedback'
import TimeText from '@/components/common/TimeText.vue'

// 服务器 → Xray → DNS: the mode used when no DNS policy applies, and what
// the server's own resolver does (the agent checks it every 10 minutes).
const props = defineProps<{ serverId: string }>()
const { t } = useI18n()
const auth = useAuthStore()
const state = useAsync((signal) => serverApi.xray(props.serverId, signal), { keepData: true })
const x = computed(() => state.data.value)

const env = computed(() => {
  const d = x.value?.dns
  if (!d) return { cls: 'text-ink-3', text: t('srv.xray.envUnknown') }
  if (d.status === 'fake_ip') return { cls: 'text-warn', text: t('srv.xray.envFakeIP') }
  if (d.status === 'unreachable') return { cls: 'text-bad', text: t('srv.xray.envDown') }
  return { cls: 'text-ok', text: t('srv.xray.envNormal') }
})
// auto mode replaced the resolver for Xray
const autoActive = computed(
  () => !!x.value && !x.value.dns_policy && x.value.dns_mode === 'auto' && !!x.value.dns && x.value.dns.status !== 'normal',
)

const saving = ref(false)
async function setMode(v: 'auto' | 'system') {
  saving.value = true
  try {
    state.data.value = await serverApi.saveXray(props.serverId, { dns_mode: v })
    feedback.success(t('common.saved'))
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}

const checking = ref(false)
let detectRun = 0
onBeforeUnmount(() => {
  detectRun++
})

async function recheck() {
  if (checking.value) return
  checking.value = true
  const token = ++detectRun
  const prevCheckedAt = x.value?.dns?.checked_at ?? ''
  try {
    const task = await serverApi.createTask(props.serverId, { kind: 'dns.detect', params: {} })
    feedback.success(t('srv.xray.sent'))
    const steps = [1000, 1500, 2500, 5000, 6000]
    for (const waitMs of steps) {
      await new Promise((r) => setTimeout(r, waitMs))
      if (token !== detectRun) return
      let taskFailed = false
      if (task?.id) {
        try {
          const curTask = await taskApi.get(task.id)
          if (curTask.status === 'failed' || curTask.status === 'cancelled') taskFailed = true
        } catch {
          // ignore if tasks:read is unavailable
        }
      }
      await state.reload()
      if (token !== detectRun) return
      if ((state.data.value?.dns?.checked_at ?? '') !== prevCheckedAt || taskFailed) break
    }
  } catch (e) {
    reportError(e)
  } finally {
    if (token === detectRun) checking.value = false
  }
}
</script>

<template>
  <section v-if="x" class="m-panel flex flex-wrap items-center gap-x-5 gap-y-2 px-4 py-3 text-[13px]">
    <span class="flex items-center gap-2">
      <span class="text-ink-3">{{ t('srv.xray.dnsMode') }}</span>
      <span v-if="x.dns_policy">{{ t('srv.xray.dnsPolicyActive') }}</span>
      <NRadioGroup
        v-else
        size="small"
        :value="x.dns_mode"
        :disabled="!auth.can('servers:write') || !x.manage || saving"
        @update:value="setMode"
      >
        <NRadioButton value="auto">{{ t('srv.xray.dnsAuto') }}</NRadioButton>
        <NRadioButton value="system">{{ t('srv.xray.dnsSystem') }}</NRadioButton>
      </NRadioGroup>
    </span>
    <span class="flex flex-wrap items-center gap-x-2 gap-y-1 whitespace-nowrap">
      <span class="text-ink-3">{{ t('srv.xray.dnsEnv') }}</span>
      <span :class="env.cls">{{ env.text }}</span>
      <span v-if="x.dns?.sample_ips?.length" class="mono hidden text-[12px] text-ink-3 sm:inline">{{ x.dns.sample_ips.slice(0, 3).join(' ') }}</span>
      <span v-if="x.dns" class="text-[12px] text-ink-3"><TimeText :value="x.dns.checked_at" /></span>
      <span v-if="autoActive" class="text-[12px] text-ok">{{ t('srv.xray.autoActive') }}</span>
    </span>
    <NButton v-if="auth.can('servers:exec_task') && x.manage" size="tiny" secondary :loading="checking" @click="recheck">
      <template #icon><RefreshCw :size="12" /></template>
      {{ t('srv.xray.recheck') }}
    </NButton>
    <span v-if="!x.manage" class="text-[12px] text-ink-3">{{ t('srv.xray.needAgent') }}</span>
  </section>
</template>
