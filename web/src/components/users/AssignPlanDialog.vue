<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDatePicker, NFormItem, NInput, NInputNumber, NModal } from 'naive-ui'
import type { EntitlementInput, Plan, ResourceRow } from '@/api/types'
import { usersApi } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'
import { formatBytes, formatDate, formatRatio } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'
import { describeReset, validityMode } from '@/components/billing/plan'

const props = defineProps<{ show: boolean; userId: string }>()
const emit = defineEmits<{ 'update:show': [boolean]; assigned: [] }>()
const { t } = useI18n()

const planId = ref<string | null>(null)
const plan = ref<Plan | null>(null)
const startsAt = ref<number | null>(null)
const priority = ref<number | null>(null)
const remark = ref('')
const saving = ref(false)

watch(
  () => props.show,
  (s) => {
    if (s) {
      planId.value = null
      plan.value = null
      startsAt.value = null
      priority.value = null
      remark.value = ''
    }
  },
)

function onPick(row: ResourceRow | null) {
  plan.value = row ? (row as unknown as Plan) : null
}

const tr = (k: string, p?: Record<string, unknown>) => (p ? t(k, p) : t(k))
const summary = computed(() => {
  const p = plan.value
  if (!p) return []
  const mode = validityMode(p as unknown as Record<string, unknown>)
  return [
    [t('fields.type'), enumLabel(p.type)],
    [t('plan.columns.traffic'), p.unlimited || p.type === 'unlimited' ? t('plan.trafficUnlimited') : formatBytes(p.traffic_bytes)],
    [
      t('plan.validity'),
      mode === 'permanent'
        ? t('plan.validityMode.permanent')
        : mode === 'fixed'
          ? t('plan.until', { date: formatDate(p.fixed_expire_at) })
          : t('plan.durationDays', { n: p.duration_days }),
    ],
    [t('plan.columns.reset'), describeReset(p.reset, tr)],
    [t('plan.columns.ratio'), formatRatio(p.ratio_num, p.ratio_den)],
  ]
})

async function submit() {
  if (!planId.value) return
  saving.value = true
  try {
    const input: EntitlementInput & { remark?: string } = { plan_id: planId.value }
    if (priority.value !== null) input.priority = priority.value
    if (remark.value.trim()) input.remark = remark.value.trim()
    if (startsAt.value) input.starts_at = new Date(startsAt.value).toISOString()
    await usersApi.assign(props.userId, input)
    feedback.success(t('ent.assigned'))
    emit('assigned')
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
    :title="t('ent.assignTitle')"
    style="width: min(520px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <NFormItem :label="t('ent.plan')" required>
      <RefSelect v-model="planId" resource="plans" :filters="{ status: 'active' }" @pick="onPick" />
    </NFormItem>
    <dl v-if="summary.length" class="m-kv -mt-2 mb-4 rounded-md bg-surface-2 px-3 py-2.5">
      <template v-for="[k, v] in summary" :key="k">
        <dt>{{ k }}</dt>
        <dd class="num">{{ v }}</dd>
      </template>
    </dl>
    <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
      <NFormItem>
        <template #label><FieldLabel :text="t('ent.startsAt')" :help="t('ent.startsNow')" /></template>
        <NDatePicker v-model:value="startsAt" type="datetime" clearable class="w-full" />
      </NFormItem>
      <NFormItem :label="t('ent.priority')">
        <NInputNumber v-model:value="priority" :precision="0" clearable :placeholder="t('common.auto')" class="w-full" />
      </NFormItem>
    </div>
    <NFormItem :label="t('fields.remark')" :show-feedback="false">
      <NInput v-model:value="remark" :maxlength="512" />
    </NFormItem>
    <div class="mt-5 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
      <NButton type="primary" :loading="saving" :disabled="!planId" @click="submit">{{ t('ent.assign') }}</NButton>
    </div>
  </NModal>
</template>
