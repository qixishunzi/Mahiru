<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NRadioButton, NRadioGroup, NSelect, NSwitch } from 'naive-ui'
import { Play, RotateCw, Square } from '@lucide/vue'
import { serverApi, taskApi, type XrayInput, type XraySettings } from '@/api/ops'
import { useAsync } from '@/composables/useAsync'
import { useEventStream } from '@/composables/useEventStream'
import { useAuthStore } from '@/stores/auth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import JsonEditor from '@/components/common/JsonEditor.vue'

// 服务器 → Xray → 配置: start / stop / restart the server's Xray, its
// optional services, and the custom configuration merged over the compiled one.
const props = defineProps<{ serverId: string; serverName: string }>()
const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('servers:write'))
const canExec = computed(() => auth.can('servers:exec_task'))

const state = useAsync((signal) => serverApi.xray(props.serverId, signal), { keepData: true })
const x = computed(() => state.data.value)

// live status from heartbeats
useEventStream(['server.metrics'], (ev) => {
  const d = ev.data as { server_id?: string; cores?: XraySettings['core'][] }
  if (d?.server_id === props.serverId && state.data.value && d.cores?.length) {
    state.data.value = { ...state.data.value, core: d.cores[0] }
  }
})

const status = computed(() => {
  const c = x.value?.core
  if (!c) return { kind: 'none', text: t('srv.xray.notRunning') }
  if (c.running) return { kind: 'ok', text: t('srv.xray.running', { version: c.version || '' }) }
  if (c.stopped) return { kind: 'stopped', text: t('srv.xray.stopped') }
  return { kind: 'bad', text: c.error ? t('srv.xray.failed', { error: c.error }) : t('srv.xray.notRunning') }
})

// --- service control ------------------------------------------------------------
const acting = ref<string | null>(null)
let pollRun = 0
onBeforeUnmount(() => {
  pollRun++
})

async function pollCoreTask(taskId: string | undefined, expectedRunning: boolean | null, prevSince: string) {
  const token = ++pollRun
  const steps = [1000, 1500, 2500, 5000, 6000]
  for (const waitMs of steps) {
    await new Promise((r) => setTimeout(r, waitMs))
    if (token !== pollRun) return
    let taskDone = false
    if (taskId) {
      try {
        const task = await taskApi.get(taskId)
        if (task.status === 'succeeded' || task.status === 'failed' || task.status === 'cancelled') {
          taskDone = true
        }
      } catch {
        // task endpoint may not be permitted; fall back to state reloads
      }
    }
    await state.reload()
    if (token !== pollRun) return
    const cur = state.data.value?.core
    const changed =
      expectedRunning !== null
        ? !!cur?.running === expectedRunning
        : !!cur && (cur.since ?? '') !== prevSince
    if (changed || (taskDone && waitMs >= 2500)) break
  }
}

async function control(kind: 'core.start' | 'core.stop' | 'core.restart') {
  if (kind === 'core.stop' && !(await confirmDialog({ content: t('srv.xray.stopConfirm', { name: props.serverName }) }))) return
  if (kind === 'core.restart' && !(await confirmDialog({ content: t('xray.confirmRestart'), danger: true }))) return
  acting.value = kind
  const prevSince = x.value?.core?.since ?? ''
  const expectedRunning = kind === 'core.start' ? true : kind === 'core.stop' ? false : null
  try {
    const task = await serverApi.createTask(props.serverId, { kind, params: {} })
    feedback.success(t('srv.xray.sent'))
    await pollCoreTask(task?.id, expectedRunning, prevSince)
  } catch (e) {
    reportError(e)
  } finally {
    acting.value = null
  }
}

// --- switches -------------------------------------------------------------------
const saving = ref<string | null>(null)
async function save(field: string, input: XrayInput) {
  saving.value = field
  try {
    state.data.value = await serverApi.saveXray(props.serverId, input)
    feedback.success(t('common.saved'))
    if (view.value === 'effective') void loadEffective()
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = null
  }
}
const logLevels = ['debug', 'info', 'warning', 'error', 'none'].map((v) => ({ label: v, value: v }))

// --- configuration --------------------------------------------------------------
const view = ref<'custom' | 'effective'>('custom')
const draft = ref<Record<string, unknown> | null>({})
const valid = ref(true)
watch(
  () => x.value?.overrides,
  (o) => {
    draft.value = o ?? {}
  },
  { immediate: true },
)
const dirty = computed(() => JSON.stringify(draft.value ?? {}) !== JSON.stringify(x.value?.overrides ?? {}))
async function saveOverrides() {
  await save('overrides', { overrides: (draft.value ?? {}) as Record<string, unknown> })
}

const effective = ref<unknown>(null)
const effectiveLoading = ref(false)
async function loadEffective() {
  effectiveLoading.value = true
  try {
    const p = await serverApi.bundlePreview(props.serverId)
    const b = p.bundle as { cores?: { config?: unknown }[] | null } | null
    effective.value = b?.cores?.[0]?.config ?? null
  } catch (e) {
    reportError(e)
  } finally {
    effectiveLoading.value = false
  }
}
watch(view, (v) => {
  if (v === 'effective') void loadEffective()
})
</script>

<template>
  <AsyncState :loading="state.loading.value && !x" :error="state.error.value" :path="`/api/v1/admin/servers/${serverId}/xray`" compact @retry="state.run">
    <section v-if="x" class="m-panel mt-3 flex flex-col gap-4 p-4">
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-[13px] text-ink-3">{{ t('srv.xray.control') }}</span>
        <NButton
          size="small"
          secondary
          :disabled="!canExec || !!x.core?.running"
          :loading="acting === 'core.start'"
          @click="control('core.start')"
        >
          <template #icon><Play :size="14" /></template>
          {{ t('srv.xray.start') }}
        </NButton>
        <NButton
          size="small"
          secondary
          :disabled="!canExec || !x.manage || !x.core?.running"
          :title="x.manage ? undefined : t('srv.xray.needAgent')"
          :loading="acting === 'core.stop'"
          @click="control('core.stop')"
        >
          <template #icon><Square :size="14" /></template>
          {{ t('srv.xray.stop') }}
        </NButton>
        <NButton size="small" secondary :disabled="!canExec || !x.core" :loading="acting === 'core.restart'" @click="control('core.restart')">
          <template #icon><RotateCw :size="14" /></template>
          {{ t('srv.xray.restart') }}
        </NButton>
        <span
          class="rounded px-2 py-0.5 text-[12.5px]"
          :class="{
            'bg-ok-soft text-ok': status.kind === 'ok',
            'bg-bad-soft text-bad': status.kind === 'bad',
            'bg-warn-soft text-warn': status.kind === 'stopped',
            'bg-surface-2 text-ink-3': status.kind === 'none',
          }"
        >
          {{ status.text }}
        </span>
      </div>

      <div class="flex flex-wrap items-center gap-x-5 gap-y-2 border-b border-line pb-4 text-[13px]">
        <label class="flex items-center gap-2" :title="x.manage ? undefined : t('srv.xray.needAgent')">
          <NSwitch
            size="small"
            :value="x.metrics"
            :disabled="!canWrite || !x.manage"
            :loading="saving === 'metrics'"
            @update:value="(v: boolean) => save('metrics', { metrics: v })"
          />
          {{ t('srv.xray.metrics') }}
          <span v-if="x.metrics" class="mono text-[12px] text-ink-3">{{ x.metrics_addr }}</span>
        </label>
        <label class="flex items-center gap-2">
          <NSwitch size="small" :value="true" disabled />
          {{ t('srv.xray.stats') }}
        </label>
        <label class="flex items-center gap-2" :title="x.manage ? undefined : t('srv.xray.needAgent')">
          <NSwitch
            size="small"
            :value="x.grpc"
            :disabled="!canWrite || !x.manage"
            :loading="saving === 'grpc'"
            @update:value="(v: boolean) => save('grpc', { grpc: v })"
          />
          gRPC
          <span v-if="x.grpc" class="mono text-[12px] text-ink-3">{{ x.grpc_addr }}</span>
        </label>
        <label class="flex items-center gap-2 whitespace-nowrap">
          {{ t('srv.xray.logLevel') }}
          <NSelect
            size="small"
            class="w-28"
            :value="x.log_level"
            :options="logLevels"
            :disabled="!canWrite"
            :loading="saving === 'log_level'"
            @update:value="(v: string) => save('log_level', { log_level: v })"
          />
        </label>
        <span v-if="!x.manage" class="text-[12px] text-ink-3">{{ t('srv.xray.needAgent') }}</span>
      </div>

      <div class="flex flex-col gap-2">
        <NRadioGroup v-model:value="view" size="small">
          <NRadioButton value="custom">{{ t('srv.xray.custom') }}</NRadioButton>
          <NRadioButton value="effective">{{ t('srv.xray.effective') }}</NRadioButton>
        </NRadioGroup>
        <template v-if="view === 'custom'">
          <div class="text-[12px] text-ink-3">{{ t('srv.xray.customHint') }}</div>
          <JsonEditor v-model="draft" expect="object" :rows="18" :readonly="!canWrite" @valid="(v: boolean) => (valid = v)" />
          <div v-if="canWrite" class="flex justify-end">
            <NButton type="primary" size="small" :disabled="!valid || !dirty" :loading="saving === 'overrides'" @click="saveOverrides">
              {{ t('srv.xray.save') }}
            </NButton>
          </div>
        </template>
        <template v-else>
          <div v-if="effectiveLoading && effective === null" class="py-6 text-center text-[12.5px] text-ink-3">…</div>
          <div v-else-if="effective === null" class="rounded-md border border-line px-4 py-6 text-center text-[12.5px] text-ink-3">
            {{ t('srv.cfgView.noXray') }}
          </div>
          <CodeBlock v-else :code="effective" max-height="60vh" />
        </template>
      </div>
    </section>
  </AsyncState>
</template>
