<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NInputNumber, NRadioButton, NRadioGroup, NSelect, NSwitch } from 'naive-ui'
import type { SiteSettings } from '@/api/types'
import { systemApi } from '@/api/system'
import { isApiError } from '@/api/client'
import { useAsync } from '@/composables/useAsync'
import { useAuthStore } from '@/stores/auth'
import { useSystemStore } from '@/stores/system'
import { LOCALES } from '@/i18n'
import { feedback, reportError } from '@/services/feedback'
import { formatDuration } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import UnitInput from '@/components/resource/UnitInput.vue'
import AgentAddressDialog from './AgentAddressDialog.vue'
import PanelIconField from './PanelIconField.vue'
import RealIpSection from './RealIpSection.vue'
import AutoLimitsEditor from '@/components/billing/AutoLimitsEditor.vue'
import { CircleCheck, CircleX, TriangleAlert } from '@lucide/vue'

// GET/PUT /settings (settings.Site). `initialized` is preserved by the server.

const { t } = useI18n()
const auth = useAuthStore()
const system = useSystemStore()
const canWrite = computed(() => auth.can('settings:write'))

// Kept in script: double slashes inside template attributes break vue-tsc codegen.
const PUBLIC_URL_EXAMPLE = 'https://panel.example.com'
const state = useAsync((signal) => systemApi.site(signal))
const form = ref<SiteSettings | null>(null)
// 节点测试: the latency check's default target is the panel
const latencyPlaceholder = computed(() => {
  const ty = form.value?.latency_type || 'tcp'
  return t('sett.latencyDefault', { eg: ty === 'tcp' ? '1.1.1.1:443' : ty === 'icmp' ? '1.1.1.1' : 'https://www.gstatic.com/generate_204' })
})
const speedSourceOptions = computed(() => [
  { label: 'Speedtest', value: 'speedtest' },
  { label: t('sett.speedCloudflare'), value: 'cloudflare' },
  { label: t('sett.speedPanel'), value: 'panel' },
])
const errors = ref<Record<string, string>>({})
// a rule error points at auto_limits.<n>.<field>
const autoErr = computed(() => (Object.keys(errors.value).some((k) => k.startsWith('auto_limits')) ? t('autoLimit.invalid') : undefined))
const saving = ref(false)
const agentAddrShow = ref(false)

// 隐藏面板地址检查: the ways the subscription address could give the panel away
const checking = ref(false)
const checkItems = ref<{ key: string; ok: boolean; warning?: boolean; detail?: string }[] | null>(null)
async function runHideCheck() {
  checking.value = true
  try {
    checkItems.value = (await systemApi.hidePanelCheck()).items
  } catch (e) {
    reportError(e)
  } finally {
    checking.value = false
  }
}
const separateSub = computed(() => {
  const f = form.value
  if (!f?.subscription_url) return false
  try {
    return new URL(f.subscription_url).host !== new URL(f.public_url || 'http://x').host
  } catch {
    return false
  }
})

let skipNextSync = false
watch(
  () => state.data.value,
  (v) => {
    if (skipNextSync) {
      skipNextSync = false
      return
    }
    if (v) form.value = { ...v }
  },
  { immediate: true },
)

async function onAgentUrlSaved(newUrl?: string) {
  let nextUrl = newUrl
  if (nextUrl === undefined) {
    try {
      nextUrl = (await systemApi.site()).agent_url
    } catch {
      return
    }
  }
  if (state.data.value) {
    skipNextSync = true
    state.data.value = { ...state.data.value, agent_url: nextUrl }
  }
  if (form.value) form.value = { ...form.value, agent_url: nextUrl }
}

const isUrl = (s: string) => {
  if (!s) return true
  try {
    const u = new URL(s)
    return (u.protocol === 'http:' || u.protocol === 'https:') && !!u.host
  } catch {
    return false
  }
}

const dirty = computed(() => !!form.value && !!state.data.value && JSON.stringify(form.value) !== JSON.stringify(state.data.value))
defineExpose({ isDirty: dirty })

async function save() {
  const f = form.value
  if (!f) return
  const e: Record<string, string> = {}
  for (const k of ['public_url', 'subscription_url'] as const) {
    f[k] = f[k].trim().replace(/\/+$/, '')
    if (!isUrl(f[k])) e[k] = t('sett.invalidUrl')
  }
  if (!f.name.trim()) e.name = t('common.required')
  errors.value = e
  if (Object.keys(e).length) return
  saving.value = true
  try {
    const saved = await systemApi.saveSite({ ...f, name: f.name.trim() })
    state.data.value = saved
    form.value = { ...saved }
    feedback.success(t('sett.saved'))
    await system.load(true).catch(() => null)
  } catch (err) {
    if (isApiError(err) && err.details.length) errors.value = err.fieldErrors()
    reportError(err)
  } finally {
    saving.value = false
  }
}

function revert() {
  if (state.data.value) form.value = { ...state.data.value }
  errors.value = {}
}

const num = (v: number | null, fallback = 0) => (v === null ? fallback : v)

// time zones offered for 时区 (others can be typed)
const TIMEZONES = [
  'Asia/Shanghai',
  'Asia/Hong_Kong',
  'Asia/Taipei',
  'Asia/Singapore',
  'Asia/Tokyo',
  'Asia/Seoul',
  'UTC',
  'Europe/London',
  'Europe/Berlin',
  'America/Los_Angeles',
  'America/New_York',
]
</script>

<template>
  <AsyncState :loading="state.loading.value && !form" :error="state.error.value" path="/api/v1/admin/settings" @retry="state.run">
    <NForm v-if="form" label-placement="top" :disabled="!canWrite" @submit.prevent="save">
      <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <section class="m-panel p-5">
          <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.general') }}</h3>
          <NFormItem :label="t('fields.name')" required :validation-status="errors.name ? 'error' : undefined" :feedback="errors.name">
            <NInput v-model:value="form.name" :maxlength="64" />
          </NFormItem>
          <NFormItem :label="t('sett.icon')" :show-feedback="false" class="mb-4">
            <PanelIconField :disabled="!canWrite" />
          </NFormItem>
          <NFormItem>
            <template #label><FieldLabel :text="t('fields.default_locale')" :help="t('sett.localeHint')" /></template>
            <NSelect v-model:value="form.default_locale" :options="LOCALES.map((l) => ({ label: l.label, value: l.value }))" />
          </NFormItem>
          <NFormItem :validation-status="errors.timezone ? 'error' : undefined" :feedback="errors.timezone">
            <template #label><FieldLabel :text="t('sett.timezone')" :help="t('sett.timezoneHint')" /></template>
            <!-- common zones; any IANA name can be typed -->
            <NSelect
              :value="form.timezone || 'Asia/Shanghai'"
              :options="TIMEZONES.map((z) => ({ label: z, value: z }))"
              filterable
              tag
              @update:value="(v: string) => form && (form.timezone = v)"
            />
          </NFormItem>
        </section>

        <section class="m-panel p-5">
          <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.addresses') }}</h3>
          <NFormItem :validation-status="errors.public_url ? 'error' : undefined" :feedback="errors.public_url">
            <template #label><FieldLabel :text="t('fields.public_url')" :help="t('sett.publicUrlHint')" /></template>
            <NInput v-model:value="form.public_url" class="mono" :placeholder="PUBLIC_URL_EXAMPLE" />
          </NFormItem>
          <NFormItem :validation-status="errors.agent_url ? 'error' : undefined" :feedback="errors.agent_url">
            <template #label><FieldLabel :text="t('fields.agent_url')" :help="t('sett.agentUrlHint')" /></template>
            <div class="flex w-full gap-2">
              <NInput :value="form.agent_url" class="mono" readonly :placeholder="t('sett.agentUrlSame')" />
              <NButton v-if="canWrite" @click="agentAddrShow = true">{{ t('agentAddr.change') }}</NButton>
            </div>
          </NFormItem>
          <NFormItem :validation-status="errors.subscription_url ? 'error' : undefined" :feedback="errors.subscription_url">
            <template #label><FieldLabel :text="t('fields.subscription_url')" :help="t('sett.subscriptionUrlHint')" /></template>
            <NInput v-model:value="form.subscription_url" class="mono" :placeholder="form.public_url" />
          </NFormItem>
          <template v-if="separateSub">
            <NFormItem :show-feedback="false" class="mb-2">
              <template #label><FieldLabel :text="t('sett.userPortal')" :help="t('sett.userPortalHint')" /></template>
              <NSwitch v-model:value="form.user_portal_on_subscription" />
            </NFormItem>
            <NFormItem v-if="form.user_portal_on_subscription" :show-feedback="false" class="mb-2">
              <template #label><FieldLabel :text="t('sett.blockUserLogin')" :help="t('sett.blockUserLoginHint')" /></template>
              <NSwitch v-model:value="form.block_user_login_on_panel" />
            </NFormItem>
            <div class="mt-2 flex items-center gap-2">
              <NButton size="small" :loading="checking" @click="runHideCheck">{{ t('sett.hideCheck') }}</NButton>
            </div>
            <ul v-if="checkItems" class="m-0 mt-2 flex list-none flex-col gap-1 p-0 text-[12.5px]">
              <li v-for="it in checkItems" :key="it.key" class="flex items-start gap-1.5">
                <CircleCheck v-if="it.ok" :size="14" class="mt-0.5 flex-none text-ok" />
                <TriangleAlert v-else-if="it.warning" :size="14" class="mt-0.5 flex-none text-warn" />
                <CircleX v-else :size="14" class="mt-0.5 flex-none text-bad" />
                <span>
                  {{ t(`sett.hide.${it.key}`) }}
                  <span v-if="it.detail" class="text-ink-3">— {{ it.detail }}</span>
                </span>
              </li>
            </ul>
          </template>
        </section>

        <RealIpSection v-model="form" />

        <section class="m-panel p-5">
          <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.nodeTests') }}</h3>
          <NFormItem :label="t('sett.latencyType')">
            <NRadioGroup :value="form.latency_type || 'tcp'" @update:value="(v: string) => form && (form.latency_type = v)">
              <NRadioButton value="tcp">TCP</NRadioButton>
              <NRadioButton value="icmp">ICMP</NRadioButton>
              <NRadioButton value="http">HTTP</NRadioButton>
            </NRadioGroup>
          </NFormItem>
          <NFormItem
            :validation-status="errors.latency_target ? 'error' : undefined"
            :feedback="errors.latency_target"
          >
            <template #label><FieldLabel :text="t('sett.latencyTarget')" :help="t('sett.latencyTargetHint')" /></template>
            <NInput
              :value="form.latency_target ?? ''"
              :placeholder="latencyPlaceholder"
              clearable
              @update:value="(v: string) => form && (form.latency_target = v)"
            />
          </NFormItem>
          <NFormItem :label="t('sett.speedSource')">
            <NSelect
              :value="form.speed_source || 'speedtest'"
              :options="speedSourceOptions"
              @update:value="(v: string) => form && (form.speed_source = v)"
            />
          </NFormItem>
        </section>

        <section class="m-panel p-5 xl:col-span-2">
          <h3 class="m-0 mb-1 flex items-center text-[14px] font-semibold">
            <FieldLabel :text="t('autoLimit.siteTitle')" :help="t('autoLimit.help')" />
          </h3>
          <p class="m-0 mb-3 text-[12px] text-ink-3">{{ t('autoLimit.siteHint') }}</p>
          <NFormItem :show-label="false" :validation-status="autoErr ? 'error' : undefined" :feedback="autoErr">
            <AutoLimitsEditor
              :model-value="form.auto_limits"
              :disabled="!canWrite"
              :empty-hint="t('autoLimit.emptySite')"
              @update:model-value="(v) => form && (form.auto_limits = v)"
            />
          </NFormItem>
        </section>

        <section class="m-panel p-5">
          <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.retention') }}</h3>
          <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
            <NFormItem
              v-for="k in ['traffic_retain_days', 'metrics_retain_days', 'audit_retain_days', 'monitor_retain_days'] as const"
              :key="k"
              :label="t(`fields.${k}`)"
            >
              <NInputNumber
                :value="form[k]"
                :min="1"
                :max="3650"
                :precision="0"
                class="w-full"
                @update:value="(v: number | null) => form && (form[k] = num(v, 1))"
              />
            </NFormItem>
          </div>
          <NFormItem :label="t('fields.monitor_notice')" class="mt-2" :show-feedback="false">
            <NSwitch v-model:value="form.monitor_notice" />
          </NFormItem>
        </section>

        <section class="m-panel p-5">
          <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.offline') }}</h3>
          <NFormItem>
            <template #label
              ><FieldLabel
                :text="t('fields.offline_grace_sec')"
                :help="`${t('sett.offlineGraceHint')} · ${formatDuration(form.offline_grace_sec)}`"
            /></template>
            <NInputNumber
              :value="form.offline_grace_sec"
              :min="0"
              :precision="0"
              :step="3600"
              class="w-full"
              @update:value="(v: number | null) => form && (form.offline_grace_sec = num(v))"
            />
          </NFormItem>
          <NFormItem>
            <template #label><FieldLabel :text="t('fields.offline_budget_bytes')" :help="t('sett.offlineBudgetHint')" /></template>
            <UnitInput
              kind="bytes"
              :model-value="form.offline_budget_bytes"
              :disabled="!canWrite"
              @update:model-value="(v) => form && (form.offline_budget_bytes = v ?? 0)"
            />
          </NFormItem>
        </section>

        <section class="m-panel p-5">
          <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.subscriptions') }}</h3>
          <NFormItem :show-feedback="false">
            <template #label><FieldLabel :text="t('fields.sub_rate_per_min')" :help="t('sett.subRateHint')" /></template>
            <NInputNumber
              :value="form.sub_rate_per_min"
              :min="1"
              :max="10000"
              :precision="0"
              class="w-full"
              @update:value="(v: number | null) => form && (form.sub_rate_per_min = num(v, 30))"
            />
          </NFormItem>
        </section>

        <section class="m-panel p-5">
          <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.integrations') }}</h3>
          <NFormItem>
            <template #label><FieldLabel :text="t('fields.mcp_enabled')" :help="t('sett.mcpHint')" /></template>
            <NSwitch v-model:value="form.mcp_enabled" />
          </NFormItem>
          <NFormItem :show-feedback="false">
            <template #label><FieldLabel :text="t('fields.telegram_mini_app')" :help="t('sett.miniAppHint')" /></template>
            <NSwitch v-model:value="form.telegram_mini_app" />
          </NFormItem>
        </section>
      </div>

      <div
        v-if="canWrite"
        class="sticky bottom-0 z-10 mt-4 flex items-center justify-end gap-2 border-t border-line bg-bg/95 py-3 backdrop-blur-sm"
      >
        <span v-if="dirty" class="mr-auto text-[12.5px] text-warn">{{ t('sett.unsaved') }}</span>
        <NButton :disabled="!dirty || saving" @click="revert">{{ t('common.reset') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving" :disabled="!dirty">{{ t('common.save') }}</NButton>
      </div>
      <div v-else class="mt-4 text-[12.5px] text-ink-3">{{ t('sett.readOnlyHint') }}</div>
    </NForm>
  </AsyncState>
  <AgentAddressDialog
    v-if="form"
    v-model:show="agentAddrShow"
    :current="state.data.value?.agent_url ?? ''"
    :public-url="form.public_url"
    @saved="onAgentUrlSaved"
  />
</template>
