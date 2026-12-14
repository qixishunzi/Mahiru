<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NSelect } from 'naive-ui'
import { Plus, X } from '@lucide/vue'
import type { SpeedTarget, SpeedtestTask } from '@/api/types'
import { SPEEDTEST_KINDS, speedtestApi } from '@/api/ops'
import { feedback, reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'
import FieldLabel from '@/components/common/FieldLabel.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import { speedKindLabel, speedTargetKindLabel } from './labels'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [SpeedtestTask] }>()
const { t } = useI18n()

interface TargetRow {
  key: number
  kind: 'node' | 'address'
  id: string | null
  addr: string
}

const URL_KINDS = new Set(['http', 'https', 'download'])
const HTTPS_PLACEHOLDER = 'https://example.com'
const HOST_PORT_PLACEHOLDER = '1.1.1.1:443'
const HOST_PLACEHOLDER = '1.1.1.1'

let seq = 0
const kind = ref<string>('tcp_ping')
const targets = ref<TargetRow[]>([])
const serverIds = ref<string[]>([])
const submitting = ref(false)
const formError = ref('')

const allowedTargetKinds = computed<('node' | 'address')[]>(() => {
  if (kind.value === 'proxy') return ['node']
  if (URL_KINDS.has(kind.value)) return ['address']
  return ['node', 'address']
})

const needsTargets = computed(() => kind.value !== 'egress')

const addrPlaceholder = computed(() => {
  if (URL_KINDS.has(kind.value)) return HTTPS_PLACEHOLDER
  if (kind.value === 'tcp_ping') return HOST_PORT_PLACEHOLDER
  return HOST_PLACEHOLDER
})

function newTarget(defaultKind?: 'node' | 'address'): TargetRow {
  const k = defaultKind ?? allowedTargetKinds.value[0] ?? 'node'
  return { key: ++seq, kind: k, id: null, addr: '' }
}

watch(
  () => props.show,
  (s) => {
    if (!s) return
    kind.value = 'tcp_ping'
    targets.value = [newTarget('node')]
    serverIds.value = []
    formError.value = ''
  },
  { immediate: true },
)

watch(kind, () => {
  formError.value = ''
  const allowed = allowedTargetKinds.value
  targets.value = targets.value.map((r) => (allowed.includes(r.kind) ? r : { ...r, kind: allowed[0]!, id: null, addr: '' }))
})

function update(i: number, patch: Partial<TargetRow>) {
  targets.value = targets.value.map((x, j) => (j === i ? { ...x, ...patch } : x))
}

const kindOptions = computed(() => SPEEDTEST_KINDS.map((k) => ({ label: speedKindLabel(k), value: k })))
const targetKindOptions = computed(() => allowedTargetKinds.value.map((k) => ({ label: speedTargetKindLabel(k), value: k })))

function built(): SpeedTarget[] {
  if (!needsTargets.value) {
    return [{ kind: 'address', addr: 'egress' }]
  }
  const out: SpeedTarget[] = []
  for (const r of targets.value) {
    if (r.kind === 'address') {
      if (r.addr.trim()) out.push({ kind: 'address', addr: r.addr.trim() })
    } else if (r.id) {
      out.push({ kind: 'node', id: r.id })
    }
  }
  return out
}

async function submit() {
  if (submitting.value) return
  const list = built()
  if (!list.length) {
    formError.value = t('spd.needTarget')
    return
  }
  if (!serverIds.value.length) {
    formError.value = t('spd.needServer')
    return
  }
  formError.value = ''
  submitting.value = true
  try {
    const task = await speedtestApi.run({ kind: kind.value, targets: list, server_ids: serverIds.value })
    feedback.success(t('spd.started'))
    emit('created', task)
    emit('update:show', false)
  } catch (e) {
    reportError(e)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AppDialog :show="show" :title="t('spd.runTitle')" :width="640" :mask-closable="!submitting" @update:show="emit('update:show', $event)">
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('spd.kind')" required>
        <NSelect v-model:value="kind" :options="kindOptions" />
      </NFormItem>
      <NFormItem
        v-if="needsTargets"
        :label="t('spd.targets')"
        required
        :validation-status="formError && !serverIds.length && built().length ? undefined : formError ? 'error' : undefined"
        :feedback="formError || undefined"
      >
        <div class="flex w-full flex-col gap-2">
          <div v-for="(r, i) in targets" :key="r.key" class="flex flex-wrap items-center gap-2 sm:flex-nowrap">
            <NSelect
              v-if="targetKindOptions.length > 1"
              :value="r.kind"
              :options="targetKindOptions"
              style="width: 140px"
              :consistent-menu-width="false"
              @update:value="(v: 'node' | 'address') => update(i, { kind: v, id: null, addr: '' })"
            />
            <div class="min-w-0 flex-1">
              <NInput
                v-if="r.kind === 'address'"
                :value="r.addr"
                class="mono"
                :placeholder="addrPlaceholder"
                @update:value="(v: string) => update(i, { addr: v })"
              />
              <RefSelect
                v-else
                resource="nodes"
                :model-value="r.id"
                @update:model-value="(v) => update(i, { id: (v as string | null) ?? null })"
              />
            </div>
            <NButton
              quaternary
              size="small"
              :disabled="targets.length <= 1"
              :aria-label="t('common.remove')"
              @click="targets = targets.filter((_, j) => j !== i)"
            >
              <template #icon><X :size="14" /></template>
            </NButton>
          </div>
          <NButton dashed size="small" @click="targets = [...targets, newTarget()]">
            <template #icon><Plus :size="14" /></template>
            {{ t('spd.addTarget') }}
          </NButton>
        </div>
      </NFormItem>
      <NFormItem
        required
        :validation-status="!needsTargets && formError ? 'error' : undefined"
        :feedback="!needsTargets && formError ? formError : undefined"
      >
        <template #label><FieldLabel :text="t('spd.probeServers')" :help="t('spd.probeServersHint')" /></template>
        <RefSelect
          resource="servers"
          multiple
          :model-value="serverIds"
          @update:model-value="(v) => (serverIds = Array.isArray(v) ? v : [])"
        />
      </NFormItem>
      <button type="submit" hidden />
    </NForm>
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton :disabled="submitting" @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="submitting" @click="submit">{{ t('spd.submit') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
