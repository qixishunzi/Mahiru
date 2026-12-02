<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NModal, NSelect } from 'naive-ui'
import { Plus, X } from '@lucide/vue'
import type { SpeedTarget, SpeedtestTask } from '@/api/types'
import { SPEEDTEST_KINDS, speedtestApi } from '@/api/ops'
import { feedback, reportError } from '@/services/feedback'
import RefSelect from '@/components/resource/RefSelect.vue'
import { speedKindLabel, speedTargetKindLabel, speedTargetResource } from './labels'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [SpeedtestTask] }>()
const { t } = useI18n()

interface TargetRow {
  key: number
  kind: string
  id: string | null
  addr: string
}

const TARGET_KINDS = ['node', 'outbound', 'address', 'chain', 'external_node']
let seq = 0
const kind = ref<string>('tcp_ping')
const targets = ref<TargetRow[]>([])
const serverIds = ref<string[]>([])
const submitting = ref(false)
const formError = ref('')

function newTarget(): TargetRow {
  return { key: ++seq, kind: 'node', id: null, addr: '' }
}

watch(
  () => props.show,
  (s) => {
    if (!s) return
    kind.value = 'tcp_ping'
    targets.value = [newTarget()]
    serverIds.value = []
    formError.value = ''
  },
  { immediate: true },
)

function update(i: number, patch: Partial<TargetRow>) {
  targets.value = targets.value.map((x, j) => (j === i ? { ...x, ...patch } : x))
}

const kindOptions = computed(() => SPEEDTEST_KINDS.map((k) => ({ label: speedKindLabel(k), value: k })))
const targetKindOptions = computed(() => TARGET_KINDS.map((k) => ({ label: speedTargetKindLabel(k), value: k })))

function built(): SpeedTarget[] {
  const out: SpeedTarget[] = []
  for (const r of targets.value) {
    if (r.kind === 'address') {
      if (r.addr.trim()) out.push({ kind: 'address', addr: r.addr.trim() })
    } else if (r.id) {
      out.push({ kind: r.kind, id: r.id })
    }
  }
  return out
}

async function submit() {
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
  <NModal
    :show="show"
    preset="card"
    :title="t('spd.runTitle')"
    style="width: min(640px, calc(100vw - 32px))"
    :bordered="false"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <NFormItem :label="t('spd.kind')" required>
        <NSelect v-model:value="kind" :options="kindOptions" />
      </NFormItem>
      <NFormItem :label="t('spd.targets')" required :validation-status="formError ? 'error' : undefined" :feedback="formError || undefined">
        <div class="flex w-full flex-col gap-2">
          <div v-for="(r, i) in targets" :key="r.key" class="flex flex-wrap items-center gap-2 sm:flex-nowrap">
            <NSelect
              :value="r.kind"
              :options="targetKindOptions"
              style="width: 140px"
              :consistent-menu-width="false"
              @update:value="(v: string) => update(i, { kind: v, id: null, addr: '' })"
            />
            <div class="min-w-0 flex-1">
              <NInput
                v-if="r.kind === 'address'"
                :value="r.addr"
                class="mono"
                :placeholder="t('spd.address')"
                @update:value="(v: string) => update(i, { addr: v })"
              />
              <RefSelect
                v-else
                :resource="speedTargetResource(r.kind) ?? 'nodes'"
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
      <NFormItem required>
        <template #label><FieldLabel :text="t('spd.probeServers')" :help="t('spd.probeServersHint')" /></template>
        <RefSelect
          resource="servers"
          multiple
          :model-value="serverIds"
          @update:model-value="(v) => (serverIds = Array.isArray(v) ? v : [])"
        />
      </NFormItem>
      <div class="mt-2 flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="submitting">{{ t('spd.submit') }}</NButton>
      </div>
    </NForm>
  </NModal>
</template>
