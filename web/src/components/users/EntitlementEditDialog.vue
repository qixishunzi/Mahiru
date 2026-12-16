<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCheckbox, NInput, NInputNumber, NModal } from 'naive-ui'
import type { EntitlementOverrides, ResetPolicy } from '@/api/types'
import { usersApi, type EntitlementRow } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'
import UnitInput from '@/components/resource/UnitInput.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import ResetPolicyEditor from '@/components/billing/ResetPolicyEditor.vue'
import RatioInput from '@/components/billing/RatioInput.vue'
import { normalizeReset } from '@/components/billing/plan'

// PATCH /entitlements/{eid}: priority, reset policy, instance overrides, remark.
// Instance overrides take precedence over the plan snapshot (docs/TRAFFIC.md).
const props = defineProps<{ show: boolean; ent: EntitlementRow }>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [] }>()
const { t } = useI18n()

interface Form {
  priority: number
  reset: ResetPolicy
  remark: string
  on: { up: boolean; down: boolean; device: boolean; conn: boolean; nodes: boolean; ratio: boolean }
  up: number | null
  down: number | null
  device: number | null
  conn: number | null
  nodes: string[]
  ratio: { num: number; den: number }
}

const form = ref<Form | null>(null)
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    const o: EntitlementOverrides = props.ent.overrides ?? {}
    form.value = {
      priority: props.ent.priority ?? 0,
      reset: normalizeReset(props.ent.reset),
      remark: props.ent.remark ?? '',
      on: {
        up: o.speed_up_bps !== undefined && o.speed_up_bps !== null,
        down: o.speed_down_bps !== undefined && o.speed_down_bps !== null,
        device: o.device_limit !== undefined && o.device_limit !== null,
        conn: o.conn_limit !== undefined && o.conn_limit !== null,
        nodes: !!o.node_ids?.length,
        ratio: (o.ratio_den ?? 0) > 0,
      },
      up: o.speed_up_bps ?? 0,
      down: o.speed_down_bps ?? 0,
      device: o.device_limit ?? 0,
      conn: o.conn_limit ?? 0,
      nodes: [...(o.node_ids ?? [])],
      ratio: { num: (o.ratio_den ?? 0) > 0 ? (o.ratio_num ?? 1) : 1, den: o.ratio_den || 1 },
    }
  },
  { immediate: true },
)

async function submit() {
  const f = form.value
  if (!f) return
  const overrides: EntitlementOverrides = {}
  if (f.on.up) overrides.speed_up_bps = f.up ?? 0
  if (f.on.down) overrides.speed_down_bps = f.down ?? 0
  if (f.on.device) overrides.device_limit = f.device ?? 0
  if (f.on.conn) overrides.conn_limit = f.conn ?? 0
  if (f.on.nodes && f.nodes.length) overrides.node_ids = f.nodes
  if (f.on.ratio) {
    overrides.ratio_num = f.ratio.num
    overrides.ratio_den = f.ratio.den
  }
  saving.value = true
  try {
    await usersApi.patchEntitlement(props.ent.id, { priority: f.priority, reset: f.reset, remark: f.remark, overrides })
    feedback.success(t('ent.done'))
    emit('saved')
    emit('update:show', false)
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('ent.editTitle')"
    style="width: min(600px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <div v-if="form" class="flex flex-col gap-4">
      <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <div class="flex flex-col gap-1">
          <span class="text-[13px]">{{ t('ent.priority') }}</span>
          <NInputNumber v-model:value="form.priority" :precision="0" />
        </div>
        <div class="flex flex-col gap-1">
          <span class="text-[13px]">{{ t('plan.reset.kind') }}</span>
          <ResetPolicyEditor v-model="form.reset" />
        </div>
      </div>

      <section>
        <div class="m-eyebrow mb-1">{{ t('ent.overrides') }}</div>
        <div class="flex flex-col divide-y divide-line rounded-md border border-line">
          <div class="flex flex-wrap items-center gap-3 px-3 py-2">
            <NCheckbox v-model:checked="form.on.up" class="w-40">{{ t('fields.speed_up_bps') }}</NCheckbox>
            <div class="min-w-[200px] flex-1"><UnitInput v-model="form.up" kind="rate" :disabled="!form.on.up" size="small" /></div>
            <span v-if="form.on.up" class="w-full text-[11.5px] text-ink-3 sm:pl-[172px]">{{ t('ent.zeroUnlimited') }}</span>
          </div>
          <div class="flex flex-wrap items-center gap-3 px-3 py-2">
            <NCheckbox v-model:checked="form.on.down" class="w-40">{{ t('fields.speed_down_bps') }}</NCheckbox>
            <div class="min-w-[200px] flex-1"><UnitInput v-model="form.down" kind="rate" :disabled="!form.on.down" size="small" /></div>
            <span v-if="form.on.down" class="w-full text-[11.5px] text-ink-3 sm:pl-[172px]">{{ t('ent.zeroUnlimited') }}</span>
          </div>
          <div class="flex flex-wrap items-center gap-3 px-3 py-2">
            <NCheckbox v-model:checked="form.on.device" class="w-40">{{ t('fields.device_limit') }}</NCheckbox>
            <NInputNumber v-model:value="form.device" :min="0" :precision="0" size="small" :disabled="!form.on.device" style="width: 140px" />
            <span v-if="form.on.device" class="text-[11.5px] text-ink-3">{{ t('ent.zeroUnlimited') }}</span>
          </div>
          <div class="flex flex-wrap items-center gap-3 px-3 py-2">
            <NCheckbox v-model:checked="form.on.conn" class="w-40">{{ t('fields.conn_limit') }}</NCheckbox>
            <NInputNumber v-model:value="form.conn" :min="0" :precision="0" size="small" :disabled="!form.on.conn" style="width: 140px" />
            <span v-if="form.on.conn" class="text-[11.5px] text-ink-3">{{ t('ent.zeroUnlimited') }}</span>
          </div>
          <div class="flex flex-wrap items-center gap-3 px-3 py-2">
            <NCheckbox v-model:checked="form.on.nodes" class="w-40">{{ t('ent.nodesScope') }}</NCheckbox>
            <div class="min-w-[200px] flex-1">
              <RefSelect v-model="form.nodes" resource="nodes" multiple size="small" :disabled="!form.on.nodes" />
            </div>
          </div>
          <div class="flex flex-wrap items-center gap-3 px-3 py-2">
            <NCheckbox v-model:checked="form.on.ratio" class="w-40">{{ t('plan.columns.ratio') }}</NCheckbox>
            <div class="min-w-[200px] flex-1">
              <RatioInput :num="form.ratio.num" :den="form.ratio.den" :disabled="!form.on.ratio" @update="(r) => form && (form.ratio = r)" />
            </div>
          </div>
        </div>
      </section>

      <div class="flex flex-col gap-1">
        <span class="text-[13px]">{{ t('fields.remark') }}</span>
        <NInput v-model:value="form.remark" type="textarea" :rows="2" :maxlength="512" />
      </div>

      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" @click="submit">{{ t('common.save') }}</NButton>
      </div>
    </div>
  </NModal>
</template>
