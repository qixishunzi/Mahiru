<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NInputNumber, NModal, NSelect, NSwitch } from 'naive-ui'
import type { AgentTask } from '@/api/types'
import { TASK_KINDS, buildTaskParams, missingTaskParams, serverApi, type TaskParamSpec } from '@/api/ops'
import { feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import JsonEditor from '@/components/common/JsonEditor.vue'
import { taskKindLabel, taskParamLabel } from './labels'

const props = defineProps<{
  show: boolean
  serverId: string
  serverName?: string
  presetKind?: string
  presetParams?: Record<string, unknown>
}>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [AgentTask] }>()
const { t } = useI18n()

const DEFAULT_KIND = 'probe.egress'
const kind = ref<string>(DEFAULT_KIND)
const values = ref<Record<string, unknown>>({})
const rawMode = ref(false)
const rawParams = ref<unknown>({})
const rawValid = ref(true)
const timeoutSec = ref<number | null>(null)
const maxAttempts = ref<number | null>(null)
const submitting = ref(false)
const missing = ref<string[]>([])

const specs = computed<TaskParamSpec[]>(() => TASK_KINDS.find((k) => k.kind === kind.value)?.params ?? [])
const kindOptions = computed(() => TASK_KINDS.map((k) => ({ label: `${taskKindLabel(k.kind)} · ${k.kind}`, value: k.kind })))

function resetValues() {
  const v: Record<string, unknown> = {}
  for (const s of specs.value) if (s.default !== undefined) v[s.name] = s.default
  values.value = { ...v, ...(props.presetKind === kind.value ? (props.presetParams ?? {}) : {}) }
  rawParams.value = buildTaskParams(specs.value, values.value)
  missing.value = []
}

watch(
  () => props.show,
  (s) => {
    if (!s) return
    kind.value = props.presetKind && TASK_KINDS.some((k) => k.kind === props.presetKind) ? props.presetKind : DEFAULT_KIND
    rawMode.value = false
    timeoutSec.value = null
    maxAttempts.value = null
    resetValues()
  },
  { immediate: true },
)

watch(kind, () => resetValues())

watch(rawMode, (raw) => {
  if (raw) rawParams.value = buildTaskParams(specs.value, values.value)
})

function setValue(name: string, v: unknown) {
  values.value = { ...values.value, [name]: v }
}

async function submit() {
  let params: Record<string, unknown>
  if (rawMode.value) {
    if (!rawValid.value) return
    params = rawParams.value && typeof rawParams.value === 'object' ? (rawParams.value as Record<string, unknown>) : {}
    missing.value = missingTaskParams(specs.value, params)
  } else {
    missing.value = missingTaskParams(specs.value, values.value)
    params = buildTaskParams(specs.value, values.value)
  }
  if (missing.value.length) return
  submitting.value = true
  try {
    const task = await serverApi.createTask(props.serverId, {
      kind: kind.value,
      params,
      timeout_sec: timeoutSec.value ?? undefined,
      max_attempts: maxAttempts.value ?? undefined,
    })
    feedback.success(t('task.createdOk'))
    emit('created', task)
    emit('update:show', false)
  } catch (e) {
    reportError(e)
  } finally {
    submitting.value = false
  }
}

const missingText = computed(() => missing.value.map((n) => taskParamLabel(n)).join(', '))
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('task.dispatchTitle', { name: serverName || serverId })"
    style="width: min(560px, calc(100vw - 32px))"
    :bordered="false"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('task.kind')" required>
        <NSelect v-model:value="kind" :options="kindOptions" filterable />
      </NFormItem>
      <div class="mb-2 flex items-center justify-between">
        <span class="m-eyebrow">{{ t('task.params') }}</span>
        <label class="flex items-center gap-2 text-[12.5px] text-ink-2">
          <NSwitch v-model:value="rawMode" size="small" />
          {{ t('task.paramsJson') }}
        </label>
      </div>
      <template v-if="rawMode">
        <JsonEditor v-model="rawParams" expect="object" :rows="8" @valid="(ok: boolean) => (rawValid = ok)" />
      </template>
      <template v-else>
        <div v-if="!specs.length" class="mb-4 text-[12.5px] text-ink-3">{{ t('task.noParams') }}</div>
        <NFormItem
          v-for="s in specs"
          :key="`${kind}:${s.name}`"
          :required="!!s.required"
          :validation-status="missing.includes(s.name) ? 'error' : undefined"
        >
          <template #label
            ><FieldLabel :text="taskParamLabel(s.name)" :help="missing.includes(s.name) ? t('common.required') : undefined"
          /></template>
          <NSelect
            v-if="s.type === 'enum'"
            :value="(values[s.name] as string | undefined) ?? null"
            :options="(s.enum ?? []).map((v) => ({ label: enumLabel(v), value: v }))"
            @update:value="(v: string) => setValue(s.name, v)"
          />
          <NInputNumber
            v-else-if="s.type === 'int'"
            :value="typeof values[s.name] === 'number' ? (values[s.name] as number) : null"
            :min="1"
            class="w-full"
            @update:value="(v: number | null) => setValue(s.name, v)"
          />
          <NInput
            v-else
            :value="(values[s.name] as string | undefined) ?? ''"
            :class="s.name === 'sha256' || s.name === 'url' ? 'mono' : ''"
            @update:value="(v: string) => setValue(s.name, v)"
          />
        </NFormItem>
      </template>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :label="t('task.timeoutSec')">
          <NInputNumber v-model:value="timeoutSec" :min="1" :max="86400" placeholder="600" class="w-full" />
        </NFormItem>
        <NFormItem :label="t('task.maxAttempts')">
          <NInputNumber v-model:value="maxAttempts" :min="1" :max="10" placeholder="1" class="w-full" />
        </NFormItem>
      </div>
      <div v-if="missing.length" class="mb-3 text-[12.5px] text-bad">{{ t('task.missing', { names: missingText }) }}</div>
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="submitting">{{ t('task.submit') }}</NButton>
      </div>
    </NForm>
  </NModal>
</template>
