<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect, NTabPane, NTabs } from 'naive-ui'
import { CircleCheck, CircleX, LoaderCircle } from '@lucide/vue'
import type { Server } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { agentAddressApi, type AgentAddressCheck, type AgentSwitchResult, type AgentSwitchRun } from '@/api/system'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'

// Changing the address agents use to reach the panel (Agent 通信地址) in
// three steps, so a wrong address never cuts the fleet off: ① check that it
// reaches this panel, ② switch one server and wait until it connects back
// through it, ③ switch the others and save.
const props = defineProps<{ show: boolean; current: string; publicUrl: string }>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [string] }>()
const { t } = useI18n()

const url = ref('')
const checking = ref(false)
const check = ref<AgentAddressCheck | null>(null)
const servers = ref<Server[]>([])
const testServer = ref<string | null>(null)
const testing = ref(false)
const tested = ref<{ ok: boolean; result: AgentSwitchResult } | null>(null)
const run = ref<AgentSwitchRun | null>(null)
let timer: ReturnType<typeof setTimeout> | null = null
let appliedTarget = ''

function stopPoll() {
  if (timer) clearTimeout(timer)
  timer = null
}

watch(
  () => props.show,
  async (s) => {
    stopPoll()
    if (!s) return
    url.value = props.current || ''
    check.value = tested.value = null
    run.value = null
    try {
      servers.value = (await resourceApi.list<Server>('servers', { page_size: 200 })).items
      const online = servers.value.filter((x) => x.status === 'online')
      testServer.value = online[0]?.id ?? null
    } catch (e) {
      reportError(e)
    }
  },
  { immediate: true },
)
onBeforeUnmount(stopPoll)

const onlineOptions = computed(() => servers.value.filter((s) => s.status === 'online').map((s) => ({ label: s.name, value: s.id })))
// a new address invalidates the earlier check and test
watch(url, () => {
  check.value = tested.value = null
})

async function runCheck() {
  checking.value = true
  try {
    check.value = await agentAddressApi.check(url.value.trim())
  } catch (e) {
    reportError(e)
  } finally {
    checking.value = false
  }
}
async function runTest() {
  if (!testServer.value) return
  testing.value = true
  try {
    tested.value = await agentAddressApi.test(url.value.trim(), testServer.value)
  } catch (e) {
    reportError(e)
  } finally {
    testing.value = false
  }
}
const canSwitch = computed(() => !!check.value?.reaches_panel && (tested.value?.ok || !onlineOptions.value.length))

async function poll() {
  if (!props.show) return
  try {
    run.value = await agentAddressApi.status()
  } catch {
    // tried again on the next round
  }
  if (!props.show) return
  if (run.value && !run.value.finished_at) timer = setTimeout(poll, 2000)
  else if (run.value?.saved) {
    feedback.success(t('agentAddr.saved'))
    emit('saved', run.value.url ?? appliedTarget)
  }
}
async function apply(target: string) {
  stopPoll()
  appliedTarget = target
  try {
    run.value = await agentAddressApi.apply(target)
    timer = setTimeout(poll, 1500)
  } catch (e) {
    reportError(e)
  }
}
async function revert() {
  if (!(await confirmDialog({ content: t('agentAddr.revertConfirm', { url: props.publicUrl }) }))) return
  await apply('')
}

// reverse proxy templates for the address, forwarding agent traffic only
const host = computed(() => check.value?.host.replace(/:\d+$/, '') ?? 'agent.example.com')
const up = computed(() => `127.0.0.1:${check.value?.panel_port || '1206'}`)
const nginx = computed(
  () => `server {
    listen 443 ssl;
    http2 on;
    server_name ${host.value};
    ssl_certificate     /path/to/fullchain.pem;
    ssl_certificate_key /path/to/privkey.pem;

    # agent connection (WebSocket): long timeouts so idle periods are not cut
    location = /api/agent/v1/ws {
        proxy_pass http://${up.value};
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
    }
    # polling, downloads, install script
    location ^~ /api/agent/ {
        proxy_pass http://${up.value};
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 120s;
    }
    location = /install-agent.sh {
        proxy_pass http://${up.value};
        proxy_set_header Host $host;
    }
    location / {
        return 404;
    }
}`,
)
const caddy = computed(
  () => `${host.value} {
    @agent path /api/agent/* /install-agent.sh
    handle @agent {
        reverse_proxy ${up.value}
    }
    handle {
        respond 404
    }
}`,
)
const resultTone = (r: string) => (r === 'switched' || r === 'already' ? 'text-ok' : r === 'pending' ? 'text-ink-3' : 'text-warn')
</script>

<template>
  <AppDialog :show="show" :width="680" fixed-height :title="t('agentAddr.title')" @update:show="emit('update:show', $event)">
    <p class="m-0 mb-4 text-[12.5px] text-ink-3">{{ t('agentAddr.about') }}</p>

    <!-- ① check -->
    <section class="mb-4">
      <div class="m-eyebrow mb-2">① {{ t('agentAddr.step1') }}</div>
      <div class="flex gap-2">
        <NInput v-model:value="url" class="mono" placeholder="https://agent.example.com" :disabled="!!run && !run.finished_at" />
        <NButton :loading="checking" :disabled="!url.trim()" @click="runCheck">{{ t('agentAddr.check') }}</NButton>
      </div>
      <div v-if="check" class="mt-2 text-[12.5px]">
        <div class="flex flex-wrap items-center gap-x-2">
          <CircleCheck v-if="check.reaches_panel" :size="14" class="text-ok" />
          <CircleX v-else :size="14" class="text-bad" />
          <span :class="check.reaches_panel ? 'text-ok' : 'text-bad'">{{
            check.reaches_panel ? t('agentAddr.reaches') : check.error || t('agentAddr.notReached')
          }}</span>
          <span v-if="check.ips.length" class="mono text-ink-3">DNS → {{ check.ips.join(', ') }}</span>
        </div>
        <details class="mt-2" :open="!check.reaches_panel">
          <summary class="cursor-pointer select-none text-ink-2">{{ t('agentAddr.proxyConfig') }}</summary>
          <NTabs type="segment" size="small" class="mt-2">
            <NTabPane name="nginx" tab="Nginx"><CodeBlock :code="nginx" class="mt-2" max-height="260px" /></NTabPane>
            <NTabPane name="caddy" tab="Caddy"><CodeBlock :code="caddy" class="mt-2" /></NTabPane>
          </NTabs>
        </details>
      </div>
    </section>

    <!-- ② one server -->
    <section class="mb-4" :class="{ 'opacity-50': !check?.reaches_panel }">
      <div class="m-eyebrow mb-2">② {{ t('agentAddr.step2') }}</div>
      <div v-if="onlineOptions.length" class="flex gap-2">
        <NSelect v-model:value="testServer" :options="onlineOptions" :disabled="!check?.reaches_panel" class="flex-1" />
        <NButton :loading="testing" :disabled="!check?.reaches_panel || !testServer" @click="runTest">{{ t('agentAddr.test') }}</NButton>
      </div>
      <div v-else class="text-[12.5px] text-ink-3">{{ t('agentAddr.noOnline') }}</div>
      <div v-if="testing" class="mt-2 flex items-center gap-2 text-[12.5px] text-ink-3">
        <LoaderCircle :size="14" class="animate-spin" />{{ t('agentAddr.testing') }}
      </div>
      <div v-else-if="tested" class="mt-2 text-[12.5px]" :class="tested.ok ? 'text-ok' : 'text-bad'">
        {{ tested.ok ? t('agentAddr.testOk') : `${t(`agentAddr.result.${tested.result.result}`)} ${tested.result.message ?? ''}` }}
      </div>
    </section>

    <!-- ③ all -->
    <section>
      <div class="m-eyebrow mb-2">③ {{ t('agentAddr.step3') }}</div>
      <p class="m-0 mb-2 text-[12.5px] text-ink-3">{{ t('agentAddr.step3Hint') }}</p>
      <ul v-if="run" class="m-0 mb-2 list-none rounded-md border border-line p-0 text-[12.5px]">
        <li v-for="r in run.results" :key="r.server_id" class="flex items-center gap-2 border-b border-line px-3 py-1.5 last:border-b-0">
          <span class="min-w-0 flex-1 truncate">{{ r.name }}</span>
          <span :class="resultTone(r.result)">{{ t(`agentAddr.result.${r.result}`) }}</span>
          <span v-if="r.message" class="max-w-[50%] truncate text-ink-3" :title="r.message">{{ r.message }}</span>
        </li>
        <li v-if="!run.finished_at" class="flex items-center gap-2 px-3 py-1.5 text-ink-3">
          <LoaderCircle :size="13" class="animate-spin" />{{ t('agentAddr.running') }}
        </li>
      </ul>
      <div v-if="run?.finished_at" class="mb-2 text-[12.5px]" :class="run.saved ? 'text-ok' : 'text-bad'">
        {{ run.saved ? t('agentAddr.saved') : run.error }}
      </div>
    </section>

    <template #footer>
      <div class="flex w-full items-center gap-2">
        <NButton v-if="current" quaternary :disabled="!!run && !run.finished_at" @click="revert">{{ t('agentAddr.revert') }}</NButton>
        <span class="flex-1" />
        <NButton @click="emit('update:show', false)">{{ t('common.close') }}</NButton>
        <NButton type="primary" :disabled="!canSwitch || (!!run && !run.finished_at)" @click="apply(url.trim())">
          {{ t('agentAddr.switchAll') }}
        </NButton>
      </div>
    </template>
  </AppDialog>
</template>
