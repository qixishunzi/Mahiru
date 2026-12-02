<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NSelect, NSwitch } from 'naive-ui'
import type { RouteAction, RouteMatch, RoutingIssue, RoutingRule } from '@/api/types'
import { routingApi } from '@/api/routing'
import { isApiError } from '@/api/client'
import { feedback, reportError } from '@/services/feedback'
import RefSelect from '@/components/resource/RefSelect.vue'
import RouteActionEditor from './RouteActionEditor.vue'
import {
  actionProblem,
  domainsText,
  invalidMatchValues,
  ipsText,
  listText,
  parseDomains,
  parseIps,
  parseList,
  rulePayload,
} from './routingModel'
import AppDialog from '@/components/common/AppDialog.vue'

// One routing rule on one screen, the way Xray writes it: a domain box and an
// IP box (geosite: / geoip: / full: / keyword: / regexp: prefixes), a few
// short conditions, then where the traffic goes.
const props = defineProps<{
  show: boolean
  policyId: string
  rule: RoutingRule | null
  issues?: RoutingIssue[]
  /** Prefill for a new rule (quick add). */
  preset?: { name: string; match: RouteMatch; action: RouteAction } | null
}>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [RoutingRule] }>()
const { t, te } = useI18n()
const kindLabel = (k: string) => (te(`route.issueKind.${k}`) ? t(`route.issueKind.${k}`) : k)

interface Form {
  name: string
  enabled: boolean
  domains: string
  ips: string
  protocol: string
  port: string
  source_port: string
  network: string | null
  source_ip: string
  users: string[]
  rule_sets: string[]
  action: RouteAction
}

const form = ref<Form>(fromRule(null))
const errors = ref<Record<string, string>>({})
const touched = ref(false)
const saving = ref(false)
/** Fields this dialog does not show are kept as they were. */
let rest: RouteMatch = {}

function fromRule(r: { name: string; enabled?: boolean; match: RouteMatch; action: RouteAction } | null): Form {
  const m = r?.match ?? {}
  return {
    name: r?.name ?? '',
    enabled: r?.enabled ?? true,
    domains: domainsText(m),
    ips: ipsText(m),
    protocol: listText(m.protocol),
    port: listText(m.port),
    source_port: listText(m.source_port),
    network: m.network || null,
    source_ip: listText(m.source_ip),
    users: [...(m.users ?? [])],
    rule_sets: [...(m.rule_sets ?? [])],
    action: JSON.parse(JSON.stringify(r?.action ?? { type: 'direct' })) as RouteAction,
  }
}

watch(
  () => props.show,
  (s) => {
    if (!s) return
    errors.value = {}
    touched.value = false
    const r = props.rule ?? (props.preset ? { ...props.preset, enabled: true } : null)
    form.value = fromRule(r)
    const m = { ...(r?.match ?? {}) }
    for (const k of [
      'geosite',
      'domain',
      'domain_suffix',
      'domain_keyword',
      'domain_regex',
      'geoip',
      'asn',
      'ip_cidr',
      'protocol',
      'port',
      'source_port',
      'network',
      'source_ip',
      'users',
      'rule_sets',
    ] as const)
      delete m[k]
    rest = m
  },
  { immediate: true },
)

const networkOptions = computed(() => [
  { label: t('route.anyNetwork'), value: '' },
  { label: 'TCP', value: 'tcp' },
  { label: 'UDP', value: 'udp' },
])

function buildMatch(): RouteMatch {
  const f = form.value
  return {
    ...rest,
    ...parseDomains(f.domains),
    ...parseIps(f.ips),
    protocol: parseList(f.protocol),
    port: parseList(f.port),
    source_port: parseList(f.source_port),
    network: f.network || undefined,
    source_ip: parseList(f.source_ip),
    users: f.users,
    rule_sets: f.rule_sets,
  }
}

/** A readable default name: the first condition and where it goes. */
function autoName(m: RouteMatch, a: RouteAction): string {
  const first =
    m.geosite?.[0] ??
    m.domain_suffix?.[0] ??
    m.domain?.[0] ??
    m.geoip?.[0] ??
    m.ip_cidr?.[0] ??
    m.protocol?.[0] ??
    m.port?.[0] ??
    t('route.anyTraffic')
  return `${first} → ${t(`route.action.${a.type || 'direct'}`)}`
}

async function submit() {
  touched.value = true
  const match = buildMatch()
  const e: Record<string, string> = {}
  const bad = invalidMatchValues(match)
  if (bad.length) e.match = t('route.invalidValue', { field: t(`route.match.${bad[0]!.field}`), value: bad[0]!.value })
  const problem = actionProblem(form.value.action)
  if (problem) e.action = t(`route.actionError.${problem}`)
  errors.value = e
  if (Object.keys(e).length) return
  const body = rulePayload({
    name: form.value.name.trim() || autoName(match, form.value.action),
    group_name: props.rule?.group_name ?? '',
    enabled: form.value.enabled,
    remark: props.rule?.remark ?? '',
    match,
    action: form.value.action,
  })
  saving.value = true
  try {
    const saved = props.rule
      ? await routingApi.updateRule(props.rule.id, body)
      : await routingApi.createRule({ ...body, policy_id: props.policyId })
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
    :width="620"
    :title="rule ? t('route.editRule') : t('route.newRule')"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <div v-if="issues?.length" class="mb-3 flex flex-col gap-1">
      <div v-for="(i, idx) in issues" :key="idx" class="rounded-md bg-warn-soft px-2.5 py-1.5 text-[12px] text-ink">
        <span class="font-medium">{{ kindLabel(i.kind) }}</span> · {{ i.message }}
      </div>
    </div>
    <NForm label-placement="top" size="small" @submit.prevent="submit">
      <div class="grid grid-cols-1 gap-x-3 sm:grid-cols-2">
        <NFormItem :label="t('route.box.domains')" :show-feedback="false" class="mb-3">
          <NInput v-model:value="form.domains" type="textarea" :rows="2" class="mono" placeholder="geosite:openai, example.com" />
        </NFormItem>
        <NFormItem :label="t('route.box.ips')" :show-feedback="false" class="mb-3">
          <NInput v-model:value="form.ips" type="textarea" :rows="2" class="mono" placeholder="geoip:cn, 10.0.0.0/8" />
        </NFormItem>
      </div>
      <div class="grid grid-cols-1 gap-x-3 sm:grid-cols-3">
        <NFormItem :label="t('route.match.protocol')" :show-feedback="false" class="mb-3">
          <NInput v-model:value="form.protocol" placeholder="bittorrent, http" />
        </NFormItem>
        <NFormItem :label="t('route.match.port')" :show-feedback="false" class="mb-3">
          <NInput v-model:value="form.port" class="mono" placeholder="80, 443, 1000-2000" />
        </NFormItem>
        <NFormItem :label="t('route.match.source_port')" :show-feedback="false" class="mb-3">
          <NInput v-model:value="form.source_port" class="mono" />
        </NFormItem>
      </div>
      <div class="grid grid-cols-1 gap-x-3 sm:grid-cols-2">
        <NFormItem :label="t('route.match.network')" :show-feedback="false" class="mb-3">
          <NSelect :value="form.network ?? ''" :options="networkOptions" @update:value="(v: string) => (form.network = v || null)" />
        </NFormItem>
        <NFormItem :label="t('route.match.source_ip')" :show-feedback="false" class="mb-3">
          <NInput v-model:value="form.source_ip" class="mono" />
        </NFormItem>
        <NFormItem :label="t('route.match.users')" :show-feedback="false" class="mb-3">
          <RefSelect
            resource="users"
            multiple
            :model-value="form.users"
            @update:model-value="(v) => (form.users = (v as string[] | null) ?? [])"
          />
        </NFormItem>
        <NFormItem :label="t('route.match.rule_sets')" :show-feedback="false" class="mb-3">
          <RefSelect
            resource="rule-sets"
            multiple
            :model-value="form.rule_sets"
            @update:model-value="(v) => (form.rule_sets = (v as string[] | null) ?? [])"
          />
        </NFormItem>
      </div>
      <div v-if="errors.match" class="mb-2 text-[12px] text-bad">{{ errors.match }}</div>
      <RouteActionEditor v-model="form.action" :show-error="touched" inline />
      <div class="grid grid-cols-1 items-end gap-x-3 sm:grid-cols-[1fr_auto]">
        <NFormItem :label="t('route.name')" :show-feedback="false">
          <NInput v-model:value="form.name" :maxlength="128" :placeholder="t('route.autoName')" />
        </NFormItem>
        <NFormItem :label="t('route.enabled')" :show-feedback="false">
          <NSwitch v-model:value="form.enabled" />
        </NFormItem>
      </div>
      <button type="submit" hidden />
    </NForm>
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" @click="submit">{{ rule ? t('common.save') : t('route.add') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
