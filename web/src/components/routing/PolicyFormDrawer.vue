<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import type { RouteAction, RoutingPolicy } from '@/api/types'
import { routingApi } from '@/api/routing'
import { isApiError } from '@/api/client'
import { feedback, reportError } from '@/services/feedback'
import { enumLabel, fieldLabel } from '@/utils/labels'
import { useBreakpoint } from '@/composables/useBreakpoint'
import RefSelect from '@/components/resource/RefSelect.vue'
import RouteActionEditor from './RouteActionEditor.vue'
import { SCOPE_ORDER, SCOPE_REF, actionProblem, cleanAction, type Scope } from './routingModel'
import AppDialog from '@/components/common/AppDialog.vue'

// `server` set: the policy of that one server (routing is configured per server); only its default action and remark are edited
const props = defineProps<{ show: boolean; policy: RoutingPolicy | null; server?: { id: string; name: string } | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [RoutingPolicy] }>()
const { t } = useI18n()
const { isMobile } = useBreakpoint()

interface PolicyForm {
  name: string
  scope: Scope
  scope_id: string | null
  priority: number
  inherit: boolean
  enabled: boolean
  default_action: RouteAction
  remark: string
}

const form = ref<PolicyForm>(blank())
const errors = ref<Record<string, string>>({})
const saving = ref(false)
const touched = ref(false)

function blank(): PolicyForm {
  return {
    name: '',
    scope: 'global',
    scope_id: null,
    priority: 100,
    inherit: true,
    enabled: true,
    default_action: { type: 'direct' },
    remark: '',
  }
}

watch(
  () => props.show,
  (s) => {
    if (!s) return
    errors.value = {}
    touched.value = false
    const p = props.policy
    form.value = p
      ? {
          name: p.name,
          scope: (SCOPE_ORDER as readonly string[]).includes(p.scope) ? (p.scope as Scope) : 'global',
          scope_id: p.scope_id,
          priority: p.priority,
          inherit: p.inherit,
          enabled: p.enabled,
          default_action: p.default_action ?? { type: 'direct' },
          remark: p.remark ?? '',
        }
      : props.server
        ? { ...blank(), name: props.server.name, scope: 'server', scope_id: props.server.id }
        : blank()
  },
  { immediate: true },
)

// each server runs one embedded Xray: the per-core scope is only kept for policies that already use it
const scopeOptions = computed(() =>
  SCOPE_ORDER.filter((s) => s !== 'core_instance' || form.value.scope === 'core_instance').map((s) => ({ label: enumLabel(s), value: s })),
)
const scopeRef = computed(() => SCOPE_REF[form.value.scope])

function setScope(s: Scope) {
  form.value = { ...form.value, scope: s, scope_id: null }
}

async function submit() {
  touched.value = true
  const e: Record<string, string> = {}
  if (!form.value.name.trim()) e.name = t('common.required')
  if (scopeRef.value && !form.value.scope_id) e.scope_id = t('route.scopeTargetRequired')
  if (actionProblem(form.value.default_action)) e.default_action = t(`route.actionError.${actionProblem(form.value.default_action)}`)
  errors.value = e
  if (Object.keys(e).length) return
  const body: Record<string, unknown> = {
    name: form.value.name.trim(),
    scope: form.value.scope,
    scope_id: scopeRef.value ? form.value.scope_id : null,
    priority: form.value.priority,
    inherit: form.value.inherit,
    enabled: form.value.enabled,
    default_action: cleanAction(form.value.default_action),
    remark: form.value.remark,
  }
  saving.value = true
  try {
    const saved = props.policy ? await routingApi.updatePolicy(props.policy.id, body) : await routingApi.createPolicy(body)
    feedback.success(t('route.saved'))
    emit('saved', saved)
    emit('update:show', false)
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <AppDialog
    :show="show"
    :width="isMobile ? '100%' : 520"
    :title="server ? t('route.defaultAction') : policy ? t('route.editPolicy') : t('route.newPolicy')"
    @update:show="emit('update:show', $event)"
  >
    <NForm label-placement="top" @submit.prevent="submit">
      <template v-if="!server">
        <NFormItem :label="t('route.name')" required :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
          <NInput v-model:value="form.name" :maxlength="128" />
        </NFormItem>
        <div class="grid grid-cols-1 gap-x-3 sm:grid-cols-2">
          <NFormItem :label="t('route.scope')" :validation-status="errors.scope ? 'error' : undefined" :feedback="errors.scope">
            <NSelect :value="form.scope" :options="scopeOptions" @update:value="setScope" />
          </NFormItem>
          <NFormItem
            :label="t('route.scopeTarget')"
            :required="!!scopeRef"
            :validation-status="errors.scope_id ? 'error' : undefined"
            :feedback="errors.scope_id"
          >
            <RefSelect
              v-if="scopeRef"
              :key="form.scope"
              :resource="scopeRef"
              :model-value="form.scope_id"
              @update:model-value="(v) => (form.scope_id = (v as string | null) ?? null)"
            />
            <NInput v-else :value="t('route.globalTarget')" disabled />
          </NFormItem>
        </div>
        <div class="grid grid-cols-1 gap-x-3 sm:grid-cols-2">
          <NFormItem>
            <template #label><FieldLabel :text="t('route.priority')" :help="t('route.priorityHint')" /></template>
            <NInputNumber v-model:value="form.priority" :min="0" :max="100000" class="w-full" />
          </NFormItem>
          <NFormItem :label="t('route.enabled')">
            <NSwitch v-model:value="form.enabled" />
          </NFormItem>
        </div>
        <NFormItem>
          <template #label><FieldLabel :text="t('route.inherit')" :help="t('route.inheritHint')" /></template>
          <NSwitch v-model:value="form.inherit" />
        </NFormItem>
      </template>
      <div class="m-eyebrow mb-2 mt-2">{{ t('route.defaultAction') }}</div>
      <RouteActionEditor v-model="form.default_action" :show-error="touched" />
      <div v-if="errors.default_action" class="-mt-2 mb-2 text-[12px] text-bad">{{ errors.default_action }}</div>
      <NFormItem :label="fieldLabel('remark')">
        <NInput v-model:value="form.remark" type="textarea" :rows="2" />
      </NFormItem>
      <button type="submit" hidden />
    </NForm>
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" @click="submit">{{ t('common.save') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
