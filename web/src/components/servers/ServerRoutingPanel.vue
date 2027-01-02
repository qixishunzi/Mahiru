<script setup lang="ts">
import { computed, h, ref, shallowRef, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NDropdown, NSelect, NTabPane, NTabs, type DropdownOption } from 'naive-ui'
import { ArrowUpRight, ChevronDown, Clapperboard, Cloud, Gauge, Pencil, Play, Plus, ScanSearch, ShieldBan, Sparkles, Tv, Zap } from '@lucide/vue'
import type { Node, RouteAction, RouteMatch, RoutingIssue, RoutingPolicy, RoutingRule, Server } from '@/api/types'
import { resourceApi } from '@/api/resources'
import AppDialog from '@/components/common/AppDialog.vue'
import { routingApi, warpApi, type WarpStatus } from '@/api/routing'
import { confirmResourceDelete } from '@/composables/useResourceDelete'
import { useAuthStore } from '@/stores/auth'
import { feedback, reportError } from '@/services/feedback'
import AsyncState from '@/components/common/AsyncState.vue'
import OutboundsPage from '@/pages/admin/outbounds/OutboundsPage.vue'
import DnsPoliciesPage from '@/pages/admin/dns/DnsPoliciesPage.vue'
import PolicyFormDrawer from '@/components/routing/PolicyFormDrawer.vue'
import RuleFormDrawer from '@/components/routing/RuleFormDrawer.vue'
import RulesTable from '@/components/routing/RulesTable.vue'
import SimulateModal from '@/components/routing/SimulateModal.vue'
import WarpCard from './WarpCard.vue'
import XrayConfigPanel from './XrayConfigPanel.vue'
import XrayDnsMode from './XrayDnsMode.vue'
import RouteActionSummary from '@/components/routing/RouteActionSummary.vue'
import { issuesByRule, sortRules } from '@/components/routing/routingModel'

// A server's Xray management: service control and configuration, its split
// rules (one routing policy per server), outbounds, DNS and load balancing.
const props = defineProps<{ server: Server }>()
const { t, te } = useI18n()
const kindLabel = (k: string) => (te(`route.issueKind.${k}`) ? t(`route.issueKind.${k}`) : k)
const auth = useAuthStore()
const canWrite = computed(() => auth.can('routing:write'))

const sub = ref<'config' | 'rules' | 'outbounds' | 'dns' | 'lb'>(auth.can('servers:read') ? 'config' : 'rules')
const simShow = ref(false)

const applyError = computed(() => {
  const s = props.server as Server & { apply_status?: string }
  if (s.last_apply_error) return s.last_apply_error
  if (s.apply_status === 'failed') return t('srv.card.sync.failed')
  return ''
})

// --- the server's policy and its rules -----------------------------------------
const policy = shallowRef<RoutingPolicy | null>(null)
const rules = shallowRef<RoutingRule[]>([])
const loading = ref(false)
const error = shallowRef<unknown>(null)
const analysis = shallowRef<RoutingIssue[] | null>(null)
const reordering = ref(false)
const highlight = ref<string | null>(null)

async function load() {
  loading.value = true
  error.value = null
  try {
    const all = await routingApi.policies()
    const mine = all.filter((p) => p.scope === 'server' && p.scope_id === props.server.id).sort((a, b) => a.priority - b.priority)
    policy.value = mine[0] ?? null
    rules.value = policy.value ? sortRules(await routingApi.rules(policy.value.id)) : []
    void analyse(false)
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}
watch(() => props.server.id, load, { immediate: true })

// Cloudflare WARP on this server (its outbound is the target of 防止送中)
const warp = shallowRef<WarpStatus | null>(null)
const outboundsKey = ref(0)
async function loadWarp() {
  try {
    warp.value = await warpApi.status(props.server.id)
  } catch {
    warp.value = null
  }
}
watch(() => props.server.id, loadWarp, { immediate: true })
function onWarpChanged(s: WarpStatus) {
  warp.value = s
  outboundsKey.value++
}

async function analyse(explicit: boolean) {
  if (!policy.value) {
    analysis.value = null
    return
  }
  try {
    analysis.value = (await routingApi.analysis(policy.value.id)).issues ?? []
    if (explicit) {
      if (analysis.value.length) feedback.warning(t('route.analysisCount', { n: analysis.value.length }))
      else feedback.success(t('route.analysisNone'))
    }
  } catch (e) {
    if (explicit) reportError(e)
  }
}
const issueMap = computed(() => issuesByRule(analysis.value))
const otherIssues = computed(() => (analysis.value ?? []).filter((i) => !i.rule_id || !rules.value.some((r) => r.id === i.rule_id)))

/** The server's policy, created on first use (routing is configured per server). */
async function ensurePolicy(): Promise<RoutingPolicy | null> {
  if (policy.value) return policy.value
  try {
    policy.value = await routingApi.createPolicy({
      name: props.server.name,
      scope: 'server',
      scope_id: props.server.id,
      priority: 100,
      inherit: true,
      enabled: true,
      default_action: { type: 'direct' },
    })
    return policy.value
  } catch (e) {
    reportError(e)
    return null
  }
}

const ruleShow = ref(false)
const editingRule = shallowRef<RoutingRule | null>(null)
const policyShow = ref(false)

const preset = shallowRef<{ name: string; match: RouteMatch; action: RouteAction } | null>(null)
async function newRule() {
  if (!(await ensurePolicy())) return
  editingRule.value = null
  preset.value = null
  ruleShow.value = true
}

const AI = ['openai', 'anthropic', 'google-gemini', 'xai', 'perplexity', 'category-ai-!cn']
const STREAMING = [
  'netflix', 'disney', 'hbo', 'youtube', 'tiktok', 'primevideo', 'hulu', 'apple-tvplus', 'discoveryplus', 'dazn',
  'spotify', 'twitch', 'bbc', 'abema', 'niconico', 'bahamut', 'viu', 'tvb', 'mytvsuper', 'kktv', 'litv',
]
// sites these services use that their geosite lists miss (internal/database/streaming.go has the same lists)
const AI_EXTRA = [
  'claude.site', 'featuregates.org', 'statsigapi.net', 'sydney.bing.com', 'edgeservices.bing.com',
  'assistant-s3-pa.googleapis.com', 'character.ai', 'suno.com',
]
// Bing search / Rewards should keep the normal egress. This is separate from
// the Copilot endpoints in AI_EXTRA, so GitHub can still use a selected node.
const BING_DIRECT = ['bing.com', 'bing.net', 'bingapis.com']
const TIKTOK_EXTRA = ['ibytedtos.com', 'ibyteimg.com', 'byteoversea.net']
const STREAMING_EXTRA = [
  'atv-ps.amazon.com', 'atv-ps-eu.amazon.com', 'atv-ps-fe.amazon.com', 'atv-ext.amazon.com', 'atv-ext-eu.amazon.com',
  'atv-ext-fe.amazon.com', 'aiv-delivery.net', 'pv-cdn.net', 'jnn-pa.googleapis.com', ...TIKTOK_EXTRA,
]
// geosite lists that hold another list's sites: google has Gemini's and
// YouTube's, meta has meta.ai, the speed tests have fast.com (Netflix)
const WIDER: Record<string, string[]> = {
  google: ['google-gemini', 'youtube', 'category-ai-!cn'],
  meta: ['category-ai-!cn'],
  'category-speedtest': ['netflix'],
}
// ready-made rules: the first ones are added at once, the last ones need an outbound picked
const QUICK: { key: string; match: RouteMatch; action: RouteAction; ask?: boolean; warp?: boolean }[] = [
  { key: 'noBt', match: { protocol: ['bittorrent'] }, action: { type: 'block' } },
  // by name too: most clients send names, which IP rules alone never see
  { key: 'noCn', match: { geosite: ['cn'], geoip: ['cn'] }, action: { type: 'block' } },
  { key: 'noPrivate', match: { geosite: ['private'], geoip: ['private'] }, action: { type: 'block' } },
  { key: 'noAds', match: { geosite: ['category-ads-all'] }, action: { type: 'block' } },
  { key: 'openaiDirect', match: { geosite: ['openai'] }, action: { type: 'direct' } },
  { key: 'bingDirect', match: { domain_suffix: BING_DIRECT }, action: { type: 'direct' } },
  { key: 'ai', match: { geosite: AI, domain_suffix: AI_EXTRA }, action: { type: 'outbound' }, ask: true },
  { key: 'streaming', match: { geosite: STREAMING, domain_suffix: STREAMING_EXTRA }, action: { type: 'outbound' }, ask: true },
  { key: 'tiktok', match: { geosite: ['tiktok'], domain_suffix: TIKTOK_EXTRA }, action: { type: 'outbound' }, ask: true },
  // Google and Meta out through WARP, so they see a Cloudflare address instead of the server's
  { key: 'viaWarp', match: { geosite: ['google', 'meta'] }, action: { type: 'outbound' }, warp: true },
  { key: 'speedtestWarp', match: { geosite: ['category-speedtest'] }, action: { type: 'outbound' }, warp: true },
]
const QUICK_ICON: Record<string, Component> = {
  openaiDirect: ArrowUpRight,
  ai: Sparkles,
  streaming: Tv,
  tiktok: Clapperboard,
  viaWarp: Cloud,
  speedtestWarp: Gauge,
}
const quickOption = (q: { key: string }): DropdownOption => ({
  key: q.key,
  label: t(`route.quick.${q.key}`),
  icon: () => h(QUICK_ICON[q.key] ?? ShieldBan, { size: 15 }),
})
const quickOptions = computed<DropdownOption[]>(() => [
  ...QUICK.filter((q) => !q.ask && !q.warp).map(quickOption),
  { type: 'divider', key: 'd' },
  ...QUICK.filter((q) => q.ask).map(quickOption),
  { type: 'divider', key: 'd2' },
  ...QUICK.filter((q) => q.warp).map(quickOption),
])
async function quickAdd(key: string) {
  const q = QUICK.find((x) => x.key === key)
  if (q?.warp && !warp.value?.installed) {
    feedback.warning(t('warp.needInstall'))
    sub.value = 'outbounds'
    return
  }
  const p = q && (await ensurePolicy())
  if (!q || !p) return
  const name = t(`route.quick.${q.key}`)
    .replace(/（.*）|\(.*\)/, '')
    .trim()
  if (q.ask) {
    void openNodePick(name, q.match)
    return
  }
  try {
    const action = q.warp ? { type: 'outbound', outbound_id: warp.value?.outbound_id } : q.action
    const r = await routingApi.createRule({ policy_id: p.id, name, enabled: true, match: q.match, action })
    await (q.key === 'bingDirect' ? placeBeforeBing(p.id, r) : placeBeforeWider(p.id, r))
    feedback.success(t('route.saved'))
    highlight.value = r.id
    void load()
  } catch (e) {
    reportError(e)
  }
}
// AI / streaming: like 从节点创建出站, pick a node and the panel links this
// server to it; the rule covers every user's traffic on this server
const pick = ref<{ name: string; match: RouteMatch } | null>(null)
const pickShow = ref(false)
const pickNode = ref<string | null>(null)
const pickNodes = shallowRef<Node[]>([])
const pickLoading = ref(false)
const pickSaving = ref(false)
const pickOptions = computed(() =>
  pickNodes.value
    .filter((n) => n.external_node_id || (n.inbound_id && n.server_id && n.server_id !== props.server.id))
    .map((n) => ({ label: n.name, value: n.id })),
)
async function openNodePick(name: string, match: RouteMatch) {
  pick.value = { name, match }
  pickNode.value = null
  pickShow.value = true
  pickLoading.value = true
  try {
    pickNodes.value = await resourceApi.all<Node>('nodes')
  } catch (e) {
    reportError(e)
  } finally {
    pickLoading.value = false
  }
}
async function savePick() {
  const p = await ensurePolicy()
  if (!p || !pick.value || !pickNode.value) return
  pickSaving.value = true
  try {
    const r = await routingApi.createRule({
      policy_id: p.id,
      name: pick.value.name,
      enabled: true,
      match: pick.value.match,
      action: { type: 'node', node_id: pickNode.value },
    })
    await placeBeforeWider(p.id, r)
    feedback.success(t('route.saved'))
    pickShow.value = false
    highlight.value = r.id
    void load()
  } catch (e) {
    reportError(e)
  } finally {
    pickSaving.value = false
  }
}
// A narrower site rule goes above a wider one that holds some of its sites,
// or those sites never reach it: TikTok above 流媒体, AI and 流媒体 above 防止送中
// (google has Gemini and YouTube).
async function placeBeforeWider(policyId: string, added: RoutingRule) {
  const sites = added.match.geosite ?? []
  if (!sites.length) return
  const i = rules.value.findIndex((x) => {
    const g = x.match.geosite ?? []
    if (!x.enabled || x.id === added.id) return false
    if (g.length > sites.length && sites.every((s) => g.includes(s))) return true
    return g.some((w) => !sites.includes(w) && (WIDER[w] ?? []).some((s) => sites.includes(s)))
  })
  if (i < 0) return
  const ids = rules.value.map((x) => x.id)
  ids.splice(i, 0, added.id)
  try {
    await routingApi.reorder(policyId, ids)
  } catch (e) {
    reportError(e, t('route.reorderFailed'))
  }
}

// Existing AI rules may already contain sydney.bing.com and edgeservices.bing.com.
// Put the direct Bing rule before them so adding it fixes an already configured
// server too. GitHub rules remain independent and keep their selected node.
async function placeBeforeBing(policyId: string, added: RoutingRule) {
  const i = rules.value.findIndex((x) => {
    if (!x.enabled || x.id === added.id) return false
    const g = x.match.geosite ?? []
    const d = x.match.domain_suffix ?? []
    return g.some((s) => AI.includes(s)) || d.some((s) => s === 'sydney.bing.com' || s === 'edgeservices.bing.com')
  })
  if (i < 0) return
  const ids = rules.value.map((x) => x.id)
  ids.splice(i, 0, added.id)
  try {
    await routingApi.reorder(policyId, ids)
  } catch (e) {
    reportError(e, t('route.reorderFailed'))
  }
}
function editRule(r: RoutingRule) {
  preset.value = null
  editingRule.value = r
  ruleShow.value = true
}
function onRuleSaved(r: RoutingRule) {
  highlight.value = r.id
  void load()
}
async function removeRule(r: RoutingRule) {
  if (await confirmResourceDelete('routing-rules', r.id, r.name || r.id)) void load()
}
async function onToggle(r: RoutingRule, enabled: boolean) {
  const before = rules.value
  rules.value = before.map((x) => (x.id === r.id ? { ...x, enabled } : x))
  try {
    await routingApi.updateRule(r.id, { enabled })
    void analyse(false)
  } catch (e) {
    rules.value = before
    reportError(e)
  }
}
async function onReorder(ids: string[]) {
  if (!policy.value) return
  const before = rules.value
  const byId = new Map(before.map((r) => [r.id, r]))
  rules.value = ids.map((id) => byId.get(id)).filter((r): r is RoutingRule => !!r)
  reordering.value = true
  try {
    await routingApi.reorder(policy.value.id, ids)
    void load()
  } catch (e) {
    rules.value = before
    reportError(e, t('route.reorderFailed'))
  } finally {
    reordering.value = false
  }
}
async function editDefault() {
  if (!(await ensurePolicy())) return
  policyShow.value = true
}
</script>

<template>
  <NTabs v-model:value="sub" type="segment" size="small" class="m-route-tabs">
    <NTabPane v-if="auth.can('servers:read')" name="config" :tab="t('srv.route.config')" display-directive="if">
      <XrayConfigPanel :server-id="server.id" :server-name="server.name" />
    </NTabPane>
    <NTabPane name="rules" :tab="t('srv.route.rules')" display-directive="if">
      <NAlert v-if="applyError" type="error" :title="t('srv.card.sync.failed')" class="mt-3 text-[12.5px]">
        {{ applyError }}
      </NAlert>
      <div class="m-panel mt-3 overflow-hidden">
        <div class="flex flex-wrap items-center gap-2 px-4 py-2.5">
          <span class="text-[12.5px] text-ink-3">{{ t('route.ruleCount', { n: rules.length }) }}</span>
          <span v-if="analysis && analysis.length" class="rounded bg-warn-soft px-1.5 text-[12px] text-warn">
            {{ t('route.analysisCount', { n: analysis.length }) }}
          </span>
          <span class="ml-auto flex flex-wrap gap-1.5">
            <NButton size="small" secondary @click="simShow = true">
              <template #icon><Play :size="13" /></template>
              {{ t('route.simulate') }}
            </NButton>
            <NButton v-if="policy" size="small" secondary @click="analyse(true)">
              <template #icon><ScanSearch :size="14" /></template>
              {{ t('route.analysisRun') }}
            </NButton>
            <NDropdown v-if="canWrite" trigger="click" :options="quickOptions" @select="quickAdd">
              <NButton size="small" secondary>
                <template #icon><Zap :size="14" /></template>
                {{ t('route.quickAdd') }}
                <ChevronDown :size="13" class="ml-1" />
              </NButton>
            </NDropdown>
            <NButton v-if="canWrite" size="small" type="primary" @click="newRule">
              <template #icon><Plus :size="15" /></template>
              {{ t('route.customRule') }}
            </NButton>
          </span>
        </div>
        <div v-if="otherIssues.length" class="flex flex-col gap-1 border-t border-line px-4 py-2.5">
          <div v-for="(iss, k) in otherIssues" :key="k" class="rounded-md bg-warn-soft px-2.5 py-1.5 text-[12px]">
            <span class="font-medium">{{ kindLabel(iss.kind) }}</span> · {{ iss.message }}
          </div>
        </div>
        <AsyncState
          :loading="loading && !rules.length && !policy"
          :error="error"
          :empty="!loading && !error && !rules.length"
          :empty-title="t('route.noRules')"
          empty-hint=""
          path="/api/v1/admin/routing-rules"
          compact
          @retry="load"
        >
          <RulesTable
            :rules="rules"
            :issues="issueMap"
            :highlight-id="highlight"
            :can-write="canWrite"
            :busy="reordering"
            @reorder="onReorder"
            @edit="editRule"
            @remove="removeRule"
            @toggle="onToggle"
            @focus="(id: string) => (highlight = id)"
          />
        </AsyncState>
        <div class="flex items-center gap-2 border-t border-line px-4 py-2.5 text-[12.5px] text-ink-3">
          <span>{{ t('route.defaultAction') }}:</span>
          <RouteActionSummary :action="policy?.default_action ?? { type: 'direct' }" />
          <NButton v-if="canWrite" size="tiny" quaternary class="ml-auto" @click="editDefault">
            <template #icon><Pencil :size="13" /></template>
            {{ t('common.edit') }}
          </NButton>
        </div>
      </div>
    </NTabPane>
    <NTabPane name="outbounds" :tab="t('srv.route.outbounds')" display-directive="if">
      <div class="mt-3 flex flex-col gap-3">
        <WarpCard :server-id="server.id" :status="warp" @changed="onWarpChanged" />
        <OutboundsPage :key="outboundsKey" :server-id="server.id" />
      </div>
    </NTabPane>
    <NTabPane name="dns" :tab="t('srv.route.dns')" display-directive="if">
      <div class="mt-3 flex flex-col gap-3">
        <XrayDnsMode v-if="auth.can('servers:read')" :server-id="server.id" />
        <DnsPoliciesPage :server-id="server.id" />
      </div>
    </NTabPane>
    <NTabPane name="lb" :tab="t('srv.route.lb')" display-directive="if">
      <div class="mt-3">
        <OutboundsPage :server-id="server.id" groups />
      </div>
    </NTabPane>
  </NTabs>

  <RuleFormDrawer
    v-if="policy"
    v-model:show="ruleShow"
    :policy-id="policy.id"
    :rule="editingRule"
    :issues="editingRule ? issueMap.get(editingRule.id) : undefined"
    :preset="preset"
    @saved="onRuleSaved"
  />
  <AppDialog v-model:show="pickShow" :title="t('route.pickNode')" :width="440">
    <NAlert v-if="!pickLoading && !pickOptions.length" type="info" class="text-[12.5px]">
      {{ t('route.pickNodeEmpty') }}
    </NAlert>
    <NSelect
      v-else
      v-model:value="pickNode"
      :options="pickOptions"
      :loading="pickLoading"
      filterable
      :placeholder="t('route.pickNode')"
      :fallback-option="false"
    />
    <template #footer>
      <div class="flex justify-end gap-2">
        <NButton @click="pickShow = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :disabled="!pickNode || !pickOptions.length" :loading="pickSaving" @click="savePick">
          {{ t('common.confirm') }}
        </NButton>
      </div>
    </template>
  </AppDialog>
  <SimulateModal
    v-model:show="simShow"
    :default-server-id="server.id"
    @focus="
      (_pid: string, rid: string) => {
        simShow = false
        highlight = rid
      }
    "
  />
  <PolicyFormDrawer v-model:show="policyShow" :policy="policy" :server="{ id: server.id, name: server.name }" @saved="load" />
</template>

<style scoped>
.m-route-tabs :deep(.n-tabs-rail) {
  max-width: 420px;
}
</style>
