<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  NAlert,
  NButton,
  NCollapse,
  NCollapseItem,
  NFormItem,
  NInput,
  NInputNumber,
  NModal,
  NRadioButton,
  NRadioGroup,
  NSwitch,
} from 'naive-ui'
import { CircleCheck, Globe, KeyRound, RefreshCw, Shuffle } from '@lucide/vue'
import { isApiError } from '@/api/client'
import type { CapFieldSpec, Inbound, Node, PresetDef, ProtocolDef, RealityCandidate, SecurityDef, Server, TransportDef } from '@/api/types'
import { networkApi, type InboundPreviewResult } from '@/api/network'
import { resourceApi } from '@/api/resources'
import { useCapabilityStore } from '@/stores/capabilities'
import { useAuthStore } from '@/stores/auth'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { feedback, reportError } from '@/services/feedback'
import { errorMessage, fieldLabel } from '@/utils/labels'
import { tOr } from '@/i18n'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import CopyText from '@/components/common/CopyText.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import TagsInput from '@/components/resource/TagsInput.vue'
import AclEditor from './AclEditor.vue'
import CapFieldInput from './CapFieldInput.vue'
import RatioInput from './RatioInput.vue'
import RealityTargetPicker from './RealityTargetPicker.vue'
import FrontProxyTemplates from './FrontProxyTemplates.vue'
import { capHelp, capLabel } from './capLabels'
import {
  INBOUND_CORE,
  allowedSecurities,
  allowedTransports,
  compareVersions,
  coreSupport,
  draftFromInbound,
  draftToBody,
  draftToPatch,
  emptyDraft,
  fieldsForCore,
  findProtocol,
  getPath,
  isBase64Key,
  isShortId,
  listenNetwork,
  missingRequired,
  normalizeTransport,
  securityFor,
  setPath,
  ss2022KeyLength,
  transportFor,
  type InboundDraft,
} from './inboundWizard'
import {
  NODE_STEPS,
  emptyNodeDraft,
  matchingPreset,
  nodeDraftFromNode,
  nodePatch,
  nodeStepForField,
  pickTarget,
  bestOwnTarget,
  presetDraft,
  suggestName,
  usablePresets,
  validHost,
  splitConnect,
  joinConnect,
  type NodeDraft,
  type WizardMode,
  FRONTABLE_TRANSPORTS,
} from './nodeWizard'

// "New node": one page. Pick a server and a protocol; below the protocol the
// admin chooses quick (name, address, port — the panel generates keys, short
// id and certificates) or professional, which shows every other option on the
// same page (transport, security, protocol settings, node fields, advanced).
// Both fill the same draft. Saving creates an inbound on the server's embedded
// Xray (the backend creates the direct node with it) and then saves the node
// fields; a new node ends on a "done" screen. With `inboundId` the same page
// edits that inbound and its node. Every option comes from the protocol
// capability registry; the backend validates and compiles again.
const props = defineProps<{ show: boolean; serverId?: string | null; inboundId?: string | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [{ inbound: Inbound; node: Node | null }] }>()
const { t } = useI18n()
const caps = useCapabilityStore()
const auth = useAuthStore()
const { isMobile } = useBreakpoint()
const CORE = INBOUND_CORE

const canWrite = computed(() => auth.can('inbounds:write'))
const readonly = computed(() => !canWrite.value)

const MODE_KEY = 'mahiru.node-wizard-mode'
function storedMode(): WizardMode {
  try {
    return localStorage.getItem(MODE_KEY) === 'pro' ? 'pro' : 'quick'
  } catch {
    return 'quick'
  }
}

// ---------------------------------------------------------------------------
// state
// ---------------------------------------------------------------------------
const draft = ref<InboundDraft>(emptyDraft())
const node = ref<NodeDraft>(emptyNodeDraft())
const original = shallowRef<Inbound | null>(null)
const originalNode = shallowRef<Node | null>(null)
const serverRow = shallowRef<Server | null>(null)
const errors = ref<Record<string, string>>({})
const saving = ref(false)
const loading = ref(false)
const loadError = shallowRef<unknown>(null)
const nameTouched = ref(false)
const mode = ref<WizardMode>('quick')
const presetId = ref('')
const target = ref('')
/** Set once a new node is created: the dialog then shows the "done" screen. */
const done = shallowRef<{ inbound: Inbound; node: Node | null } | null>(null)
/** Certificate picked by quick mode for a TLS preset (shown on the done screen). */
const autoCert = shallowRef<{ name: string; self_signed: boolean } | null>(null)

/** Creating (not editing). Stays true after the inbound exists so a retry and the done screen keep the same mode. */
const isNew = computed(() => !props.inboundId)
const isEdit = computed(() => !!original.value)
const hasNode = computed(() => !isEdit.value || !!originalNode.value)
const quick = computed(() => isNew.value && mode.value === 'quick')
/** Fields the quick view shows: errors on anything else open the professional view. */
const QUICK_FIELDS = ['server_id', 'name', 'host', 'port']

// Shadowsocks 2022 and classic Shadowsocks are one protocol told apart by the cipher
const protoKey = (protocol: string, method: unknown) =>
  protocol === 'shadowsocks' && String(method ?? '').startsWith('2022-') ? 'shadowsocks2022' : protocol
const presetKey = (p: PresetDef) => protoKey(p.protocol, p.settings?.method)
const activeKey = computed(() => protoKey(draft.value.protocol, draft.value.settings.method))
/** A TLS layer without a certificate: the panel picks or creates one on save. */
const needsAutoCert = computed(() => isNew.value && draft.value.security.type === 'tls' && !getPath(draft.value.security, 'certificate_id'))

async function loadServer(id: string | null) {
  serverRow.value = null
  if (!id) return
  try {
    serverRow.value = await resourceApi.get<Server>('servers', id)
  } catch {
    // the select still works; region defaults stay empty
  }
}

/** The direct node the backend created for an inbound. */
async function findNode(inboundId: string): Promise<Node | null> {
  const r = await resourceApi.list<Node>('nodes', { inbound_id: inboundId, page_size: 50 })
  return r.items.find((n) => n.type === 'direct' && !n.parent_node_id) ?? null
}

async function start() {
  draft.value = emptyDraft()
  node.value = emptyNodeDraft()
  original.value = null
  originalNode.value = null
  serverRow.value = null // a reopened dialog must not keep the last server
  errors.value = {}
  preview.value = null
  previewError.value = null
  generatedPublicKey.value = ''
  nameTouched.value = false
  done.value = null
  autoCert.value = null
  presetId.value = ''
  target.value = ''
  targetSource.value = 'preset'
  ownCheck.value = ''
  mode.value = props.inboundId ? 'pro' : storedMode()
  loadError.value = null
  loading.value = true
  try {
    await caps.loadProtocols()
    if (props.inboundId) {
      const ib = await networkApi.getInbound(props.inboundId)
      original.value = ib
      draft.value = draftFromInbound(ib)
      const [n] = await Promise.all([findNode(ib.id), loadServer(ib.server_id)])
      originalNode.value = n
      node.value = n ? nodeDraftFromNode(n) : { ...emptyNodeDraft(), name: ib.name, remark: ib.remark }
      nameTouched.value = true
    } else {
      if (props.serverId) await loadServer(props.serverId)
      draft.value.server_id = props.serverId ?? null
      node.value = emptyNodeDraft(serverRow.value)
      // both modes start from the recommended preset; without presets only step by step works
      applyPreset(presets.value[0] ?? null)
      if (!presets.value.length) mode.value = 'pro'
      node.value.name = suggestedName.value
    }
  } catch (e) {
    loadError.value = e
  } finally {
    loading.value = false
  }
}

// ---------------------------------------------------------------------------
// registry derived options (Xray only)
// ---------------------------------------------------------------------------
const reg = computed(() => caps.protocols)
const protocol = computed<ProtocolDef | null>(() => findProtocol(reg.value, draft.value.protocol))
const support = computed(() => coreSupport(protocol.value, CORE))
const transports = computed<TransportDef[]>(() => allowedTransports(reg.value, draft.value.protocol, CORE))
const securities = computed<SecurityDef[]>(() => allowedSecurities(reg.value, draft.value.protocol, CORE))
const transportDef = computed(() => transports.value.find((x) => x.id === normalizeTransport(draft.value.transport.type)) ?? null)
const securityDef = computed(() => securities.value.find((x) => x.id === (draft.value.security.type || 'none')) ?? null)
const allTransportFields = computed(() => fieldsForCore(transportDef.value?.fields, CORE))
// the common ones in view; XHTTP's tuning (padding, reuse, up/down split…) folded away
const TRANSPORT_BASIC = new Set(['path', 'host', 'mode', 'service_name', 'max_early_data', 'early_data_header'])
const transportFields = computed(() => allTransportFields.value.filter((f) => TRANSPORT_BASIC.has(f.name)))
const transportAdvanced = computed(() => allTransportFields.value.filter((f) => !TRANSPORT_BASIC.has(f.name)))
const transportAdvancedOpen = computed(() =>
  transportAdvanced.value.some((f) => {
    const v = fieldValue('transport', f.name)
    return !!fieldError('transport', f) || (v !== undefined && v !== '' && v !== false && !(Array.isArray(v) && !v.length))
  }),
)
const securityFields = computed(() => fieldsForCore(securityDef.value?.fields, CORE))
const settingFields = computed(() => fieldsForCore(protocol.value?.settings, CORE))
const requiredSettings = computed(() => settingFields.value.filter((f) => f.required))
const optionalSettings = computed(() => settingFields.value.filter((f) => !f.required))
const network = computed(() => listenNetwork(reg.value, draft.value.protocol, draft.value.transport.type))
const isReality = computed(() => draft.value.security.type === 'reality')
const isInfra = computed(() => protocol.value?.category === 'infra')
const ssKeyLen = computed(() => (draft.value.protocol === 'shadowsocks' ? ss2022KeyLength(String(draft.value.settings.method ?? '')) : 0))
const xrayVersion = computed(() => serverRow.value?.capabilities?.cores?.xray?.version ?? '')
const versionTooOld = computed(
  () => !!support.value?.min_version && !!xrayVersion.value && compareVersions(xrayVersion.value, support.value.min_version) < 0,
)
const portRange = computed(() => {
  const s = serverRow.value
  return s && s.port_range_start > 0 ? `${s.port_range_start}–${s.port_range_end}` : ''
})
const portOutOfRange = computed(() => {
  const s = serverRow.value
  const p = draft.value.port
  if (!s || !p || p <= 0 || s.port_range_start <= 0 || s.port_range_end <= 0) return ''
  if (p < s.port_range_start || p > s.port_range_end) {
    return t('nodew.portOutOfRange', { port: p, range: `${s.port_range_start}–${s.port_range_end}` })
  }
  return ''
})
// what clients connect to when the node sets no address (internal/nodespec ServerAddress)
const serverAddress = computed(() => {
  const s = serverRow.value
  return s ? s.comm_address || s.public_ipv4 || s.public_ipv6 || '' : ''
})
const hostPlaceholder = computed(() =>
  serverAddress.value ? t('nodew.hostDefault', { addr: serverAddress.value }) : t('nodew.hostServer'),
)
const suggestedName = computed(() =>
  suggestName({
    region: node.value.region || serverRow.value?.region,
    server: serverRow.value?.name,
    protocol: activeKey.value === 'shadowsocks2022' ? 'Shadowsocks 2022' : protocol.value?.name,
    // the transport tells VLESS REALITY + Vision / XHTTP / gRPC apart
    transport: transportDef.value && transportDef.value.id !== 'raw' ? transportDef.value.name : undefined,
    // "TLS" says nothing for a protocol that always runs over it (Hysteria 2)
    security: protocol.value?.requires_tls ? undefined : securityDef.value?.name,
  }),
)
// a new node's name follows the suggestion until the admin types one
watch(suggestedName, (n) => {
  if (isNew.value && !nameTouched.value && !done.value) node.value.name = n
})

// ---------------------------------------------------------------------------
// quick mode: presets
// ---------------------------------------------------------------------------
const presets = computed(() => usablePresets(reg.value))
// one chip per protocol; a protocol with several ready-made combinations
// (VLESS: REALITY + Vision / XHTTP / gRPC…) shows them as a second row
const protocolChips = computed(() => presets.value.filter((p, i, all) => all.findIndex((x) => presetKey(x) === presetKey(p)) === i))
const variants = computed(() => presets.value.filter((p) => presetKey(p) === activeKey.value))
/** The preset the draft is now (exactly, else the protocol's first one, so an edited inbound shows its protocol too). */
const activePreset = computed(() => matchingPreset(variants.value, draft.value) ?? variants.value[0] ?? null)
const activeVariantId = computed(() => matchingPreset(variants.value, draft.value)?.id ?? '')
const realityDest = computed(() => String(getPath(draft.value.security, 'reality.dest') ?? ''))

function presetName(p: PresetDef): string {
  const proto = findProtocol(reg.value, p.protocol)?.name ?? p.protocol
  const sec = p.security !== 'none' ? (reg.value?.securities.find((x) => x.id === p.security)?.name ?? p.security) : ''
  return tOr(`nodew.preset.${p.id}.name`, [proto, sec].filter(Boolean).join(' '))
}
/** Short protocol name for the protocol chips, e.g. "VLESS", "Shadowsocks 2022". */
const presetChip = (p: PresetDef) => tOr(`nodew.preset.${p.id}.chip`, presetName(p))
const presetVariant = (p: PresetDef) => tOr(`nodew.preset.${p.id}.variant`, presetName(p))
function chooseVariant(p: PresetDef) {
  if (readonly.value || isEdit.value || activeVariantId.value === p.id) return
  applyPreset(p)
}

/** Makes the draft the preset (server kept; port and keys left for the panel to generate). */
function applyPreset(p: PresetDef | null) {
  if (!p) return
  presetId.value = p.id
  if (p.security === 'reality' && !target.value) target.value = pickTarget(reg.value?.reality_targets)
  const port = draft.value.port
  draft.value = presetDraft(reg.value, p, draft.value.server_id, target.value)
  draft.value.port = port
  generatedPublicKey.value = ''
  errors.value = Object.fromEntries(Object.entries(errors.value).filter(([k]) => k === 'server_id' || k === 'name'))
}
function choosePreset(p: PresetDef) {
  if (readonly.value || isEdit.value || presetKey(p) === activeKey.value) return
  applyPreset(p)
}
// "steal yourself": one of the admin's own domains as the REALITY target
const ownTargetShow = ref(false)
function setTarget(domain: string) {
  target.value = domain
  setPath(draft.value.security, 'reality.dest', `${domain}:443`)
  setPath(draft.value.security, 'reality.server_names', [domain])
  clearError('security.reality.dest')
  clearError('security.reality.server_names')
}
function useOwnTarget(domain: string) {
  setTarget(domain)
  targetSource.value = 'picked'
  ownCheck.value = ''
}
function shuffleTarget() {
  setTarget(pickTarget(reg.value?.reality_targets, Math.random, target.value))
  targetSource.value = 'picked'
  ownCheck.value = ''
}

// A new REALITY node uses one of the admin's own domains by default: once a
// server is picked, that server checks them and the best one replaces the
// large site the preset started with. Picking or shuffling by hand stops it.
const targetSource = ref<'preset' | 'auto' | 'picked'>('preset')
const ownCheck = ref<'' | 'probing' | 'none' | 'failed'>('')
const ownProbes = new Map<string, { at: number; rows: Promise<RealityCandidate[]> }>()
let ownSeq = 0
async function autoOwnTarget() {
  const seq = ++ownSeq
  const sid = draft.value.server_id
  if (loading.value || isEdit.value || readonly.value || !isReality.value || !sid || targetSource.value === 'picked') {
    if (targetSource.value !== 'picked') ownCheck.value = ''
    return
  }
  let hit = ownProbes.get(sid)
  if (!hit || Date.now() - hit.at > 10 * 60_000) {
    hit = { at: Date.now(), rows: networkApi.realityTargets(sid, []) }
    ownProbes.set(sid, hit)
    ownCheck.value = 'probing'
  }
  try {
    const best = bestOwnTarget(await hit.rows, draft.value.port)
    if (seq !== ownSeq) return
    if (best) {
      setTarget(best)
      targetSource.value = 'auto'
      ownCheck.value = ''
    } else {
      // none of the admin's domains works from this server: back to a large site
      if (targetSource.value === 'auto') setTarget(pickTarget(reg.value?.reality_targets))
      targetSource.value = 'preset'
      ownCheck.value = 'none'
    }
  } catch {
    ownProbes.delete(sid)
    if (seq !== ownSeq) return
    if (targetSource.value === 'auto') setTarget(pickTarget(reg.value?.reality_targets))
    targetSource.value = 'preset'
    ownCheck.value = 'failed'
  }
}
watch(
  () => [draft.value.server_id, isReality.value, draft.value.port, loading.value] as const,
  () => void autoOwnTarget(),
)
const ownHint = computed(() => {
  if (!isReality.value) return null
  if (ownCheck.value === 'probing') return { text: t('reality.autoProbing'), tone: 'text-ink-3' }
  if (ownCheck.value === 'none') return { text: t('reality.autoNone'), tone: 'text-ink-3' }
  if (ownCheck.value === 'failed') return { text: t('reality.autoFailed'), tone: 'text-warn' }
  if (targetSource.value === 'auto') return { text: t('reality.autoOwn'), tone: 'text-ok' }
  return null
})

function setMode(m: WizardMode) {
  if (m === mode.value) return
  if (m === 'quick') {
    // the quick view shows a preset: keep the draft if it still is one, otherwise start over from it
    const match = matchingPreset(presets.value, draft.value)
    if (match) presetId.value = match.id
    else applyPreset(activePreset.value ?? presets.value[0] ?? null)
  }
  mode.value = m
  try {
    localStorage.setItem(MODE_KEY, m)
  } catch {
    // storage unavailable: the choice lasts until the dialog closes
  }
}

// ---------------------------------------------------------------------------
// selections
// ---------------------------------------------------------------------------
function onServer(id: string | null, row: Server | null) {
  draft.value.server_id = id
  serverRow.value = row
  clearError('server_id')
  // a new node starts with the server's region
  if (!isEdit.value) {
    node.value.region = row?.region ?? ''
    node.value.country_code = row?.country_code ?? ''
  }
}

function pickTransport(tr: TransportDef) {
  if (readonly.value || normalizeTransport(draft.value.transport.type) === tr.id) return
  draft.value.transport = transportFor(reg.value, tr.id, CORE)
}

function pickSecurity(s: SecurityDef) {
  if (readonly.value || (draft.value.security.type || 'none') === s.id) return
  // a TLS layer on the inbound itself replaces a TLS front
  if (s.id !== 'none' && frontTLS.value) frontTLS.value = false
  draft.value.security = securityFor(reg.value, s.id, CORE)
}

// --- TLS terminated in front of Xray (your own nginx / Caddy, Cloudflare Tunnel or CDN, Lucky) ---
// Xray then listens in plain on 127.0.0.1; clients speak TLS to the front with
// the domain as SNI and Host, on the front's port; the address is optional
// (e.g. a preferred CDN IP).
const frontable = computed(() => FRONTABLE_TRANSPORTS.includes(normalizeTransport(draft.value.transport.type)))
const frontTLS = computed<boolean>({
  get: () => node.value.share_overrides?.tls === 'external',
  set: (on) => {
    const ov = { ...(node.value.share_overrides ?? {}) }
    if (on) {
      ov.tls = 'external'
      draft.value.security = securityFor(reg.value, 'none', CORE)
      draft.value.listen = '127.0.0.1'
      // XTLS Vision needs TLS on the inbound itself
      if (draft.value.settings.flow) draft.value.settings = { ...draft.value.settings, flow: '' }
      if (!node.value.port) node.value.port = 443
    } else {
      delete ov.tls
      delete ov.sni
      if (draft.value.listen === '127.0.0.1') draft.value.listen = ''
      node.value.port = 0
    }
    node.value.share_overrides = ov
  },
})
// The connect address as typed, "host" or "host:port": the port is the
// node's own public port (a relay or NAT port), otherwise the inbound's.
// With TLS in front, the address and port have fields of their own.
const connectText = ref('')
watch(
  () => [node.value.host, node.value.port, frontTLS.value] as const,
  ([host, port, front]) => {
    if (front) return
    const cur = splitConnect(connectText.value)
    if (!cur || cur.host !== host || cur.port !== port) connectText.value = joinConnect(host, port)
  },
  { immediate: true },
)
function setConnect(v: string) {
  connectText.value = v
  const c = splitConnect(v)
  if (c) {
    node.value.host = c.host
    node.value.port = c.port
  }
  clearError('host')
}
const frontDomain = computed<string>({
  get: () => String(node.value.share_overrides?.sni ?? ''),
  set: (v) => (node.value.share_overrides = { ...(node.value.share_overrides ?? {}), sni: v.trim() }),
})
const frontPath = computed(() =>
  String(
    (normalizeTransport(draft.value.transport.type) === 'grpc' ? draft.value.transport.service_name : draft.value.transport.path) ?? '',
  ),
)

type Root = 'transport' | 'security' | 'settings'
function fieldValue(root: Root, name: string): unknown {
  return getPath(draft.value[root], name)
}
function clearError(key: string) {
  if (!errors.value[key]) return
  const next = { ...errors.value }
  delete next[key]
  errors.value = next
}
function setField(root: Root, name: string, value: unknown) {
  setPath(draft.value[root] as object, name, value)
  clearError(`${root}.${name}`)
}

// ---------------------------------------------------------------------------
// port allocation, REALITY keys
// ---------------------------------------------------------------------------
const allocating = ref(false)
async function allocatePort() {
  if (!draft.value.server_id) return
  allocating.value = true
  try {
    const r = await networkApi.allocatePort({ server_id: draft.value.server_id, network: network.value })
    draft.value.port = r.port
    clearError('port')
    feedback.success(t('inb.wizard.allocated', { port: r.port }))
  } catch (e) {
    reportError(e)
  } finally {
    allocating.value = false
  }
}

const generatingKeys = ref(false)
const generatedPublicKey = ref('')
async function generateKeys() {
  generatingKeys.value = true
  try {
    const k = await networkApi.realityKeys()
    draft.value.reality_private_key = k.private_key
    generatedPublicKey.value = k.public_key
    const ids = (getPath(draft.value.security, 'reality.short_ids') as string[] | undefined) ?? []
    if (!ids.length && k.short_id) setPath(draft.value.security, 'reality.short_ids', [k.short_id])
    feedback.success(t('inb.wizard.keysGenerated'))
  } catch (e) {
    reportError(e)
  } finally {
    generatingKeys.value = false
  }
}
const publicKey = computed(
  () => generatedPublicKey.value || (getPath(original.value?.security, 'reality.public_key') as string | undefined) || '',
)
const hasStoredRealityKey = computed(() => !!original.value?.reality_private_key)
const hasStoredSsKey = computed(() => !!original.value?.ss_server_key)

// ---------------------------------------------------------------------------
// validation & navigation
// ---------------------------------------------------------------------------
function validateStep(i: number): Record<string, string> {
  const e: Record<string, string> = {}
  const req = t('common.required')
  const d = draft.value
  switch (NODE_STEPS[i]) {
    case 'server':
      if (!d.server_id) e.server_id = req
      break
    case 'protocol':
      if (!d.protocol) e.protocol = req
      break
    case 'security':
      if (!transportDef.value) e['transport.type'] = req
      for (const k of missingRequired(allTransportFields.value, d.transport, 'transport')) e[k] = req
      if (!securityDef.value) e['security.type'] = req
      for (const k of missingRequired(securityFields.value, d.security, 'security')) e[k] = req
      for (const sid of (getPath(d.security, 'reality.short_ids') as string[] | undefined) ?? []) {
        if (!isShortId(sid)) e['security.reality.short_ids'] = t('inb.wizard.shortIdInvalid', { v: sid })
      }
      break
    case 'port':
      if (d.port < 0 || d.port > 65535) e.port = t('inb.wizard.portInvalid')
      for (const k of missingRequired(settingFields.value, d.settings, 'settings')) e[k] = req
      if (d.ss_server_key && ssKeyLen.value && !isBase64Key(d.ss_server_key, ssKeyLen.value)) {
        e.ss_server_key = t('inb.wizard.ssKeyInvalid', { n: ssKeyLen.value })
      }
      if (d.allow_anonymous && !d.source_acl.allow.length) e.source_acl = t('inb.wizard.anonymousNeedsAcl')
      break
    case 'node':
      if (!(hasNode.value ? node.value.name : d.name).trim()) e.name = req
      if (hasNode.value && !frontTLS.value) {
        const c = splitConnect(connectText.value)
        if (!c || (c.host && !validHost(c.host))) e.host = t('nodew.hostInvalid')
      } else if (hasNode.value && node.value.host.trim() && !validHost(node.value.host)) e.host = t('nodew.hostInvalid')
      if (frontTLS.value && !validHost(frontDomain.value)) e.front_domain = t('front.domainRequired')
      break
  }
  return e
}

/** Every error on the page (professional view), in form order. */
const allErrors = computed(() => Object.entries(errors.value).sort(([a], [b]) => nodeStepForField(a) - nodeStepForField(b)))
function err(path: string): string | undefined {
  return errors.value[path]
}
function fieldError(root: string, f: CapFieldSpec) {
  return err(`${root}.${f.name}`)
}
/** Human label of an error path ("security.reality.dest" → registry label). */
function errLabel(path: string): string {
  const [root, ...rest] = path.split('.')
  if (rest.length && (root === 'transport' || root === 'security' || root === 'settings')) return capLabel(rest.join('.'))
  return fieldLabel(path.split('.').pop() ?? path)
}

// ---------------------------------------------------------------------------
// preview & save
// ---------------------------------------------------------------------------
const preview = shallowRef<InboundPreviewResult | null>(null)
const previewError = shallowRef<unknown>(null)
const previewLoading = ref(false)

/** The inbound to save: it carries the node's name unless the two were named differently before. */
function inboundBody(): InboundDraft {
  if (!hasNode.value) return draft.value
  const synced = !original.value || original.value.name === originalNode.value?.name
  return synced ? { ...draft.value, name: node.value.name.trim() } : draft.value
}

async function runPreview() {
  if (!draft.value.server_id || !draft.value.protocol) return
  previewLoading.value = true
  previewError.value = null
  try {
    preview.value = await networkApi.inboundPreviewUnsaved(draftToBody(inboundBody()))
  } catch (e) {
    preview.value = null
    previewError.value = e
  } finally {
    previewLoading.value = false
  }
}
const listenSockets = computed(() =>
  (preview.value?.listen ?? []).map((s) => `${(s.Network ?? s.network ?? '').toUpperCase()} ${s.Port ?? s.port ?? ''}`.trim()),
)

function applyServerErrors(e: unknown): boolean {
  if (isApiError(e) && e.details.length) {
    const map: Record<string, string> = {}
    for (const d of e.details) map[d.field] = d.message
    errors.value = map
    return true
  }
  return false
}

async function saveNode(n: Node | null): Promise<Node | null> {
  if (!n) return null
  if (frontTLS.value && !node.value.host.trim()) node.value.host = frontDomain.value
  const patch = nodePatch(node.value, nodeDraftFromNode(n))
  if (!Object.keys(patch).length) return n
  return resourceApi.update<Node>('nodes', n.id, patch)
}

async function save() {
  // quick: only the server, name, address and port are asked; professional: the whole page
  const steps = quick.value ? [0, NODE_STEPS.length - 1] : NODE_STEPS.map((_, i) => i)
  const pending = needsAutoCert.value
  const e: Record<string, string> = {}
  for (const i of steps) Object.assign(e, validateStep(i))
  // a TLS layer without a certificate gets one automatically below
  if (pending) delete e['security.certificate_id']
  if (Object.keys(e).length) {
    errors.value = e
    return
  }
  if (pending && draft.value.server_id) {
    saving.value = true
    try {
      const c = await networkApi.autoCertificate(draft.value.server_id)
      setPath(draft.value.security, 'certificate_id', c.certificate_id)
      autoCert.value = { name: c.name, self_signed: c.self_signed }
    } catch (err) {
      saving.value = false
      if (applyServerErrors(err)) feedback.error(errorMessage(err))
      else reportError(err)
      return
    }
  }
  return persist()
}

async function persist() {
  saving.value = true
  errors.value = {}
  try {
    let ib: Inbound
    if (original.value) {
      const patch = draftToPatch(inboundBody(), original.value)
      ib = Object.keys(patch).length ? await networkApi.updateInbound(original.value.id, patch) : original.value
    } else {
      ib = await networkApi.createInbound(draftToBody(inboundBody()))
      // from here on a retry edits what was created instead of creating it twice
      original.value = ib
      draft.value = draftFromInbound(ib)
      originalNode.value = await findNode(ib.id)
    }
    const saved = await saveNode(originalNode.value)
    feedback.success(isNew.value ? t('nodew.created') : t('nodew.saved'))
    emit('saved', { inbound: ib, node: saved })
    if (isNew.value) done.value = { inbound: ib, node: saved }
    else emit('update:show', false)
  } catch (e) {
    if (applyServerErrors(e)) {
      feedback.error(errorMessage(e))
      // a generated value was refused: open the step that holds it
      if (quick.value && Object.keys(errors.value).some((k) => !QUICK_FIELDS.includes(k))) mode.value = 'pro'
    } else reportError(e)
  } finally {
    saving.value = false
  }
}

const title = computed(() =>
  props.inboundId ? t('nodew.titleEdit', { name: originalNode.value?.name ?? original.value?.name ?? '' }) : t('nodew.titleNew'),
)
// e.g. "VLESS · REALITY", "VLESS · WebSocket · TLS", "Hysteria 2"
const doneProtocol = computed(() =>
  [
    protocol.value?.name,
    transportDef.value && transportDef.value.id !== 'raw' ? transportDef.value.name : '',
    securityDef.value && securityDef.value.id !== 'none' && !protocol.value?.requires_tls ? securityDef.value.name : '',
  ]
    .filter(Boolean)
    .join(' · '),
)
const doneName = computed(() => done.value?.node?.name ?? done.value?.inbound.name ?? '')
// one size for every mode and step, so switching never resizes the dialog
const width = computed(() => (isMobile.value ? 'calc(100vw - 16px)' : 'min(800px, 96vw)'))

// declared last: start() touches every piece of state above
watch(
  () => props.show,
  (s) => {
    if (s) void start()
  },
  { immediate: true },
)
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="title"
    :mask-closable="false"
    :style="{ width }"
    :content-style="{ height: 'min(620px, calc(100vh - 210px))', flex: 'none', overflowY: 'auto' }"
    :segmented="{ content: true, footer: 'soft' }"
    @update:show="emit('update:show', $event)"
  >
    <AsyncState
      v-if="loading || loadError"
      :loading="loading"
      :error="loadError"
      :path="inboundId ? `/api/v1/admin/inbounds/${inboundId}` : '/api/v1/admin/capabilities/protocols'"
      @retry="start"
    />
    <!-- created: what was set up -->
    <div v-else-if="done" class="flex flex-col gap-4">
      <div class="flex flex-col items-center gap-2 pt-4 text-center">
        <CircleCheck :size="40" class="text-ok" />
        <div class="text-[16px] font-medium text-ink">
          {{ t('nodew.doneTitle', { name: doneName }) }}
        </div>
      </div>
      <dl class="m-kv w-full rounded-md border border-line bg-surface-2 px-4 py-3">
        <dt>{{ t('inb.wizard.server') }}</dt>
        <dd>{{ serverRow?.name ?? '—' }}</dd>
        <dt>{{ t('fields.protocol') }}</dt>
        <dd>{{ doneProtocol }}</dd>
        <dt>{{ t('fields.port') }}</dt>
        <dd class="num">{{ done.inbound.port }}</dd>
        <template v-if="isReality">
          <dt>{{ t('nodew.quick.target') }}</dt>
          <dd class="mono">{{ realityDest }}</dd>
        </template>
        <template v-if="frontTLS">
          <dt>{{ t('front.domain') }}</dt>
          <dd class="mono">{{ frontDomain }}:{{ node.port || 443 }}</dd>
        </template>
        <template v-if="autoCert">
          <dt>{{ t('nodew.quick.cert') }}</dt>
          <dd>
            {{ autoCert.name }}<span v-if="autoCert.self_signed" class="text-ink-3"> · {{ t('nodew.quick.certPinned') }}</span>
          </dd>
        </template>
      </dl>
      <div v-if="frontTLS">
        <div class="m-eyebrow mb-2">{{ t('front.configs') }}</div>
        <FrontProxyTemplates
          :domain="frontDomain"
          :port="done.inbound.port"
          :transport="normalizeTransport(draft.transport.type)"
          :path="frontPath"
        />
      </div>
    </div>

    <template v-else>
      <NAlert v-if="readonly" type="info" :show-icon="false" class="mb-3">{{ t('inb.wizard.readonly') }}</NAlert>
      <NAlert v-if="!quick && allErrors.length" type="error" :show-icon="false" class="mb-4">
        <div v-for="[k, msg] in allErrors" :key="k" class="text-[12.5px]">
          <span class="font-medium">{{ errLabel(k) }}</span> — {{ msg }}
        </div>
      </NAlert>

      <div class="flex flex-col">
        <!-- server -->
        <NFormItem
          :label="t('inb.wizard.server')"
          required
          :validation-status="err('server_id') ? 'error' : undefined"
          :feedback="err('server_id')"
        >
          <div class="flex w-full flex-col gap-1.5">
            <RefSelect
              resource="servers"
              :model-value="draft.server_id"
              :disabled="!!serverId || isEdit || readonly"
              :clearable="false"
              @pick="(row) => onServer(row ? row.id : null, row as unknown as Server | null)"
            />
            <div v-if="serverRow" class="flex flex-wrap items-center gap-2 text-[12.5px] text-ink-3">
              <StatusTag :value="serverRow.status" field="status" />
              <span>{{ [serverRow.country_code, serverRow.region].filter(Boolean).join(' · ') }}</span>
              <span v-if="xrayVersion" class="mono">Xray {{ xrayVersion }}</span>
            </div>
          </div>
        </NFormItem>

        <!-- protocol -->
        <div class="m-eyebrow mb-2">{{ t('fields.protocol') }}</div>
        <div class="flex flex-wrap gap-2">
          <button
            v-for="p in protocolChips"
            :key="p.id"
            type="button"
            class="m-pill"
            :class="{ 'm-pill--on': presetKey(p) === activeKey }"
            :disabled="readonly || isEdit"
            @click="choosePreset(p)"
          >
            {{ presetChip(p) }}
          </button>
        </div>
        <div v-if="variants.length > 1" class="mt-3 flex flex-wrap gap-1.5 border-t border-line-strong pt-3">
          <button
            v-for="p in variants"
            :key="p.id"
            type="button"
            class="m-pill m-pill--sm"
            :class="{ 'm-pill--on': activeVariantId === p.id }"
            :disabled="readonly || isEdit"
            @click="chooseVariant(p)"
          >
            {{ presetVariant(p) }}
          </button>
        </div>
        <NAlert v-if="versionTooOld" type="warning" :show-icon="false" class="mt-3">
          {{ t('inb.wizard.minVersionWarn', { need: support?.min_version ?? '', have: xrayVersion }) }}
        </NAlert>

        <!-- quick / professional: the rest of the form on this page -->
        <div v-if="isNew" class="mb-1 mt-4">
          <NRadioGroup :value="mode" @update:value="(m: WizardMode) => setMode(m)">
            <NRadioButton value="quick">{{ t('nodew.mode.quick') }}</NRadioButton>
            <NRadioButton value="pro">{{ t('nodew.mode.pro') }}</NRadioButton>
          </NRadioGroup>
        </div>

        <div class="mt-3 grid grid-cols-1 gap-x-4 sm:grid-cols-[minmax(0,1fr)_200px]">
          <NFormItem
            :label="t('nodew.quick.name')"
            required
            class="sm:col-span-2"
            :validation-status="err('name') ? 'error' : undefined"
            :feedback="err('name')"
          >
            <NInput
              v-if="hasNode"
              v-model:value="node.name"
              :disabled="readonly"
              :placeholder="suggestedName || t('inb.wizard.namePlaceholder')"
              @update:value="nameTouched = true"
            />
            <NInput v-else v-model:value="draft.name" :disabled="readonly" />
          </NFormItem>
          <NFormItem
            v-if="hasNode"
            :label="frontTLS ? t('front.connect') : t('nodew.host')"
            :validation-status="err('host') ? 'error' : undefined"
            :feedback="err('host')"
          >
            <NInput
              v-if="frontTLS"
              v-model:value="node.host"
              clearable
              :disabled="readonly"
              :placeholder="t('front.connectDefault')"
            />
            <NInput
              v-else
              :value="connectText"
              clearable
              :disabled="readonly"
              :placeholder="hostPlaceholder"
              @update:value="(v: string | null) => setConnect(v ?? '')"
            />
          </NFormItem>
          <NFormItem
            :label="t('fields.port')"
            :validation-status="err('port') ? 'error' : portOutOfRange ? 'warning' : undefined"
            :feedback="err('port') || portOutOfRange || undefined"
          >
            <div class="flex w-full gap-1.5">
              <NInputNumber
                :value="draft.port || null"
                :min="1"
                :max="65535"
                clearable
                :disabled="readonly"
                class="min-w-0 flex-1"
                :placeholder="portRange ? t('nodew.portRandomRange', { range: portRange }) : t('nodew.portRandom')"
                @update:value="(v: number | null) => (draft.port = v ?? 0)"
              />
              <NButton v-if="!quick" secondary :loading="allocating" :disabled="readonly || !draft.server_id" @click="allocatePort">
                <template #icon><Shuffle :size="14" /></template>
              </NButton>
            </div>
          </NFormItem>
        </div>

        <!-- TLS in front of Xray: shown for transports that can sit behind a proxy, CDN or tunnel -->
        <div v-if="frontable && hasNode" class="mt-1 rounded-md border border-line px-4 py-3">
          <label class="flex items-center justify-between gap-3">
            <FieldLabel :text="t('front.title')" :help="t('front.help')" />
            <NSwitch v-model:value="frontTLS" :disabled="readonly" />
          </label>
          <div v-if="frontTLS" class="mt-3 grid grid-cols-1 gap-x-4 sm:grid-cols-2">
            <NFormItem
              :label="t('front.domain')"
              required
              :validation-status="err('front_domain') ? 'error' : undefined"
              :feedback="err('front_domain')"
            >
              <NInput v-model:value="frontDomain" :disabled="readonly" placeholder="ws.example.com" />
            </NFormItem>
            <NFormItem :label="t('front.port')">
              <NInputNumber
                :value="node.port || null"
                :min="1"
                :max="65535"
                :disabled="readonly"
                placeholder="443"
                class="w-full"
                @update:value="(v: number | null) => (node.port = v ?? 443)"
              />
            </NFormItem>
          </div>
        </div>

        <!-- quick: what the panel generates -->
        <div v-if="quick" class="mt-1 rounded-md border border-line bg-surface-2 px-4 py-3">
          <div class="m-eyebrow mb-2">{{ t('nodew.quick.auto') }}</div>
          <dl class="m-kv">
            <template v-if="isReality">
              <dt>{{ t('nodew.quick.target') }}</dt>
              <dd class="flex flex-wrap items-center gap-x-2">
                <span class="mono">{{ realityDest }}</span>
                <span v-if="ownHint" class="text-[12px]" :class="ownHint.tone">{{ ownHint.text }}</span>
                <NButton size="tiny" quaternary :disabled="readonly" @click="shuffleTarget">
                  <template #icon><RefreshCw :size="12" /></template>
                  {{ t('nodew.quick.shuffle') }}
                </NButton>
                <NButton size="tiny" quaternary :disabled="readonly || !draft.server_id" @click="ownTargetShow = true">
                  <template #icon><Globe :size="12" /></template>
                  {{ t('reality.useOwn') }}
                </NButton>
              </dd>
              <dt>{{ t('nodew.quick.keys') }}</dt>
              <dd>{{ t('nodew.quick.realityKeysAuto') }}</dd>
            </template>
            <template v-else-if="ssKeyLen">
              <dt>{{ t('nodew.quick.keys') }}</dt>
              <dd>{{ t('nodew.quick.ssKeyAuto') }}</dd>
            </template>
            <template v-if="needsAutoCert">
              <dt>{{ t('nodew.quick.cert') }}</dt>
              <dd>{{ t('nodew.quick.certAuto') }}</dd>
            </template>
            <dt>{{ t('nodew.quick.users') }}</dt>
            <dd>
              {{
                draft.protocol === 'socks' || draft.protocol === 'http' ? t('nodew.quick.usersAutoUserPass') : t('nodew.quick.usersAuto')
              }}
            </dd>
          </dl>
        </div>

        <!-- professional: every option, on the same page -->
        <template v-else>
          <section class="m-sec">
            <div class="m-eyebrow mb-2">{{ t('fields.transport') }}</div>
            <div class="flex flex-wrap gap-2">
              <button
                v-for="tr in transports"
                :key="tr.id"
                type="button"
                class="m-pill"
                :class="{ 'm-pill--on': normalizeTransport(draft.transport.type) === tr.id }"
                :disabled="readonly"
                @click="pickTransport(tr)"
              >
                {{ tr.name }}
              </button>
            </div>
            <div v-if="transportFields.length" class="mt-3 grid grid-cols-1 gap-x-4 md:grid-cols-2">
              <NFormItem
                v-for="f in transportFields"
                :key="f.name"
                :label="capLabel(f.name)"
                :required="!!f.required"
                :validation-status="fieldError('transport', f) ? 'error' : undefined"
                :feedback="fieldError('transport', f)"
              >
                <template #label><FieldLabel :text="capLabel(f.name)" :help="capHelp(f.help)" /></template>
                <CapFieldInput
                  :field="f"
                  :model-value="fieldValue('transport', f.name)"
                  :disabled="readonly"
                  @update:model-value="(v) => setField('transport', f.name, v)"
                />
              </NFormItem>
            </div>
            <NCollapse v-if="transportAdvanced.length" class="mt-1" :default-expanded-names="transportAdvancedOpen ? ['adv'] : []">
              <NCollapseItem :title="t('nodew.transportAdvanced')" name="adv">
                <div class="grid grid-cols-1 gap-x-4 md:grid-cols-2">
                  <NFormItem
                    v-for="f in transportAdvanced"
                    :key="f.name"
                    :label="capLabel(f.name)"
                    :validation-status="fieldError('transport', f) ? 'error' : undefined"
                    :feedback="fieldError('transport', f)"
                  >
                    <template #label><FieldLabel :text="capLabel(f.name)" :help="capHelp(f.help)" /></template>
                    <CapFieldInput
                      :field="f"
                      :model-value="fieldValue('transport', f.name)"
                      :disabled="readonly"
                      @update:model-value="(v) => setField('transport', f.name, v)"
                    />
                  </NFormItem>
                </div>
              </NCollapseItem>
            </NCollapse>
          </section>

          <section class="m-sec">
            <div class="m-eyebrow mb-2">{{ t('fields.security') }}</div>
            <div class="flex flex-wrap gap-2">
              <button
                v-for="sec in securities"
                :key="sec.id"
                type="button"
                class="m-pill"
                :class="{ 'm-pill--on': (draft.security.type || 'none') === sec.id }"
                :disabled="readonly"
                @click="pickSecurity(sec)"
              >
                {{ sec.name }}
              </button>
            </div>
            <div v-if="isReality" class="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1">
              <NButton size="small" secondary :disabled="readonly || !draft.server_id" @click="ownTargetShow = true">
                <template #icon><Globe :size="14" /></template>
                {{ t('reality.useOwn') }}
              </NButton>
              <span v-if="ownHint" class="text-[12px]" :class="ownHint.tone">{{ ownHint.text }}</span>
            </div>
            <div v-if="securityFields.length" class="mt-3 grid grid-cols-1 gap-x-4 md:grid-cols-2">
              <NFormItem
                v-for="f in securityFields"
                :key="f.name"
                :required="!!f.required && !(f.name === 'certificate_id' && needsAutoCert)"
                :validation-status="fieldError('security', f) ? 'error' : undefined"
              >
                <template #label
                  ><FieldLabel
                    :text="capLabel(f.name)"
                    :help="
                      fieldError('security', f) ?? (f.name === 'certificate_id' && isNew ? t('nodew.certAutoIfEmpty') : capHelp(f.help))
                    "
                /></template>
                <CapFieldInput
                  :field="f"
                  :model-value="fieldValue('security', f.name)"
                  :disabled="readonly"
                  @update:model-value="(v) => setField('security', f.name, v)"
                />
              </NFormItem>
            </div>
            <div v-if="isReality" class="mt-1 rounded-md border border-line bg-surface-2 px-4 py-3">
              <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
                <span class="m-eyebrow">{{ t('inb.wizard.realityKeys') }}</span>
                <NButton size="small" secondary :loading="generatingKeys" :disabled="readonly" @click="generateKeys">
                  <template #icon><KeyRound :size="14" /></template>
                  {{ t('inb.wizard.generateKeys') }}
                </NButton>
              </div>
              <dl class="m-kv">
                <dt>{{ t('inb.wizard.privateKey') }}</dt>
                <dd>
                  {{
                    draft.reality_private_key
                      ? t('inb.wizard.privateKeyNew')
                      : hasStoredRealityKey
                        ? t('inb.wizard.privateKeyKept')
                        : t('inb.wizard.privateKeyAuto')
                  }}
                </dd>
                <dt>{{ t('inb.wizard.publicKey') }}</dt>
                <dd>
                  <CopyText v-if="publicKey" :text="publicKey" />
                  <span v-else class="text-ink-3">{{ t('inb.wizard.publicKeyLater') }}</span>
                </dd>
              </dl>
              <div v-if="err('reality_private_key')" class="mt-2 text-[12px] text-bad">
                {{ err('reality_private_key') }}
              </div>
            </div>
          </section>

          <section v-if="requiredSettings.length || ssKeyLen" class="m-sec">
            <div class="m-eyebrow mb-2">{{ t('nodew.protocolSettings') }}</div>
            <div class="grid grid-cols-1 gap-x-4 md:grid-cols-2">
              <NFormItem
                v-for="f in requiredSettings"
                :key="f.name"
                :label="capLabel(f.name)"
                required
                :validation-status="fieldError('settings', f) ? 'error' : undefined"
                :feedback="fieldError('settings', f) ?? capHelp(f.help)"
              >
                <CapFieldInput
                  :field="f"
                  :model-value="fieldValue('settings', f.name)"
                  :disabled="readonly"
                  @update:model-value="(v) => setField('settings', f.name, v)"
                />
              </NFormItem>
              <NFormItem
                v-if="ssKeyLen"
                class="md:col-span-2"
                :validation-status="err('ss_server_key') ? 'error' : undefined"
                :feedback="err('ss_server_key')"
              >
                <template #label
                  ><FieldLabel :text="t('fields.ss_server_key')" :help="t('inb.wizard.ssKeyHint', { n: ssKeyLen })"
                /></template>
                <NInput
                  v-model:value="draft.ss_server_key"
                  type="password"
                  show-password-on="click"
                  class="mono"
                  :disabled="readonly"
                  :placeholder="hasStoredSsKey ? t('common.unchangedSecret') : t('inb.wizard.ssKeyAuto')"
                  :input-props="{ autocomplete: 'off' }"
                />
              </NFormItem>
            </div>
          </section>

          <section v-if="hasNode" class="m-sec">
            <div class="m-eyebrow mb-2">{{ t('nodew.nodeSection') }}</div>
            <div class="grid grid-cols-1 gap-x-4 md:grid-cols-2">
              <NFormItem :label="t('fields.region')" :feedback="err('region')" :validation-status="err('region') ? 'error' : undefined">
                <NInput v-model:value="node.region" :disabled="readonly" />
              </NFormItem>
              <NFormItem
                :label="t('fields.country_code')"
                :feedback="err('country_code')"
                :validation-status="err('country_code') ? 'error' : undefined"
              >
                <NInput v-model:value="node.country_code" :maxlength="2" class="mono" :disabled="readonly" placeholder="JP" />
              </NFormItem>
              <NFormItem :label="t('fields.tags')" class="md:col-span-2">
                <TagsInput v-model="node.tags" :disabled="readonly" />
              </NFormItem>
              <NFormItem :label="t('node.ratio')">
                <!-- one multiplier for both directions -->
                <RatioInput
                  :num="node.ratio_down_num"
                  :den="node.ratio_down_den"
                  :disabled="readonly"
                  @update:num="(v: number) => ((node.ratio_up_num = v), (node.ratio_down_num = v))"
                  @update:den="(v: number) => ((node.ratio_up_den = v), (node.ratio_down_den = v))"
                />
              </NFormItem>
              <NFormItem :label="t('fields.sort')">
                <NInputNumber v-model:value="node.sort" :precision="0" :disabled="readonly" class="w-full" />
              </NFormItem>
              <NFormItem :label="t('fields.visible')">
                <NSwitch v-model:value="node.visible" :disabled="readonly" />
              </NFormItem>
              <NFormItem :label="t('fields.remark')" class="md:col-span-2">
                <NInput v-model:value="node.remark" type="textarea" :rows="2" :disabled="readonly" />
              </NFormItem>
            </div>
          </section>

          <NCollapse class="mt-2">
            <NCollapseItem :title="t('nodew.advanced')" name="advanced">
              <div class="grid grid-cols-1 gap-x-4 md:grid-cols-2">
                <NFormItem
                  v-for="f in optionalSettings"
                  :key="f.name"
                  :label="capLabel(f.name)"
                  :validation-status="fieldError('settings', f) ? 'error' : undefined"
                  :feedback="fieldError('settings', f) ?? capHelp(f.help)"
                >
                  <CapFieldInput
                    :field="f"
                    :model-value="fieldValue('settings', f.name)"
                    :disabled="readonly"
                    @update:model-value="(v) => setField('settings', f.name, v)"
                  />
                </NFormItem>
                <NFormItem :label="t('fields.listen')" :validation-status="err('listen') ? 'error' : undefined" :feedback="err('listen')">
                  <NInput v-model:value="draft.listen" :disabled="readonly" class="mono" placeholder="0.0.0.0 / ::" />
                </NFormItem>
                <NFormItem
                  :label="t('fields.extra_listen')"
                  :feedback="err('extra_listen')"
                  :validation-status="err('extra_listen') ? 'error' : undefined"
                >
                  <TagsInput v-model="draft.extra_listen" cidr :disabled="readonly" />
                </NFormItem>
              </div>
              <div class="mb-3 flex flex-wrap gap-x-8 gap-y-3">
                <label class="flex items-center gap-2 text-[13px]">
                  <NSwitch v-model:value="draft.enabled" :disabled="readonly" />
                  {{ t('fields.enabled') }}
                </label>
                <label class="flex items-center gap-2 text-[13px]">
                  <NSwitch v-model:value="draft.sniffing" :disabled="readonly" />
                  {{ t('fields.sniffing') }}
                </label>
              </div>
              <div class="m-eyebrow mb-2">{{ t('fields.source_acl') }}</div>
              <AclEditor
                :model-value="draft.source_acl"
                :disabled="readonly"
                :allow-error="err('source_acl')"
                @update:model-value="(a) => (draft.source_acl = { allow: a.allow ?? [], deny: a.deny ?? [] })"
              />
              <label v-if="isInfra" class="mt-4 flex items-center gap-2 text-[13px]">
                <NSwitch v-model:value="draft.allow_anonymous" :disabled="readonly" />
                {{ t('fields.allow_anonymous') }}
              </label>
            </NCollapseItem>
            <NCollapseItem :title="t('inb.wizard.previewTitle')" name="preview">
              <div class="mb-2 flex justify-end">
                <NButton size="small" secondary :loading="previewLoading" @click="runPreview">{{ t('inb.wizard.previewRun') }}</NButton>
              </div>
              <AsyncState
                :loading="previewLoading && !preview"
                :error="previewError"
                :empty="!previewLoading && !previewError && !preview"
                :empty-title="t('inb.wizard.previewEmpty')"
                empty-hint=""
                path="/api/v1/admin/inbounds/preview"
                compact
                @retry="runPreview"
              >
                <div v-if="preview" class="flex flex-col gap-2">
                  <div class="flex flex-wrap items-center gap-2 text-[12.5px] text-ink-2">
                    <span v-for="sk in listenSockets" :key="sk" class="mono">{{ sk }}</span>
                  </div>
                  <CodeBlock :code="preview.config" max-height="360px" />
                </div>
              </AsyncState>
            </NCollapseItem>
          </NCollapse>
        </template>
      </div>
    </template>

    <RealityTargetPicker v-model:show="ownTargetShow" :server-id="draft.server_id" :port="draft.port" @pick="useOwnTarget" />

    <template #footer>
      <div v-if="done" class="flex w-full justify-end">
        <NButton type="primary" @click="emit('update:show', false)">{{ t('common.done') }}</NButton>
      </div>
      <div v-else class="flex w-full justify-end">
        <NButton v-if="canWrite" type="primary" :loading="saving" :disabled="loading" @click="save">
          {{ isNew ? t('nodew.create') : t('common.save') }}
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.m-pill {
  height: 32px;
  padding: 0 14px;
  border: 1px solid var(--m-border);
  border-radius: 999px;
  background: var(--m-surface);
  color: var(--m-text-2);
  font-size: 13px;
  cursor: pointer;
  transition:
    border-color 0.12s ease,
    background-color 0.12s ease,
    color 0.12s ease;
}
.m-pill:hover:not(:disabled) {
  border-color: var(--m-border-strong);
  color: var(--m-text);
}
.m-pill--on {
  border-color: var(--m-brand);
  background: var(--m-brand-soft);
  color: var(--m-brand-ink);
  font-weight: 500;
}
.m-pill--sm {
  height: 26px;
  padding: 0 10px;
  font-size: 12px;
}
.m-pill:disabled {
  cursor: default;
}
.m-pill:disabled:not(.m-pill--on) {
  opacity: 0.55;
}
.m-sec {
  margin-top: 14px;
  padding-top: 14px;
  border-top: 1px solid var(--m-border);
}
.m-choice {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  text-align: left;
  padding: 10px 12px;
  border: 1px solid var(--m-border);
  border-radius: 8px;
  background: var(--m-surface);
  cursor: pointer;
  transition:
    border-color 0.12s ease,
    background-color 0.12s ease;
}
.m-choice:hover:not(:disabled) {
  border-color: var(--m-border-strong);
}
.m-choice:disabled {
  cursor: default;
}
.m-choice--on {
  border-color: var(--m-brand);
  background: var(--m-brand-softer);
}
.m-choice--muted:not(.m-choice--on) {
  opacity: 0.82;
}
</style>
