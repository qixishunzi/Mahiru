<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NInput, NInputNumber, NSelect, NSwitch } from 'naive-ui'
import { Dices } from '@lucide/vue'
import type { CapFieldSpec, MuxSpec, ProxySpec, SecuritySpec, ShadowTLSSpec, TransportSpec, WireGuardSpec } from '@/api/types'
import { useCapabilityStore } from '@/stores/capabilities'
import JsonEditor from '@/components/common/JsonEditor.vue'
import TagsInput from '@/components/resource/TagsInput.vue'
import Labeled from './Labeled.vue'
import { capLabel, capHelp } from './capLabels'
import {
  authFields,
  clientSettings,
  emptyProxySpec,
  outboundProtocols,
  outboundSecurities,
  outboundTransports,
  randomSecret,
  randomUUID,
  supportsMux,
  supportsShadowTLS,
  supportsUDP,
} from './proxySpec'

// Client-side proxy parameters (model.ProxySpec) for outbounds and external
// nodes. Protocols, transports, security layers and their fields come from
// the capability registry. Values masked by the server ("******") are kept
// unless the admin types a new value.

const props = withDefaults(
  defineProps<{ modelValue: ProxySpec | null | undefined; wireguard?: boolean; disabled?: boolean }>(),
  { wireguard: false, disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [ProxySpec] }>()
const { t } = useI18n()
const caps = useCapabilityStore()

onMounted(() => {
  void caps.loadProtocols().catch(() => null)
})

const MASK = '******'
const reg = computed(() => caps.protocols)
const v = computed<ProxySpec>(() => {
  const base = props.modelValue ?? emptyProxySpec(props.wireguard ? 'wireguard' : '')
  return { ...base, transport: base.transport ?? { type: 'raw' }, tls: base.tls ?? { type: 'none' } }
})

const protocols = computed(() => outboundProtocols(reg.value))
const proto = computed(() => protocols.value.find((p) => p.id === v.value.protocol) ?? null)
const transports = computed(() => outboundTransports(reg.value, proto.value))
const securities = computed(() => outboundSecurities(reg.value, proto.value))
const transportDef = computed(() => transports.value.find((x) => x.id === (v.value.transport.type || 'raw')) ?? null)
const auth = computed(() => authFields(proto.value?.auth))
const extras = computed(() => clientSettings(proto.value))
const tlsType = computed(() => v.value.tls.type || 'none')

function patch(p: Partial<ProxySpec>) {
  emit('update:modelValue', { ...v.value, ...p })
}
function patchTransport(p: Partial<TransportSpec>) {
  patch({ transport: { ...v.value.transport, ...p } })
}
function patchTls(p: Partial<SecuritySpec>) {
  patch({ tls: { ...v.value.tls, ...p } })
}
function patchReality(key: 'public_key' | 'short_id' | 'spider_x', x: string) {
  patchTls({ reality: { ...(v.value.tls.reality ?? {}), [key]: x || undefined } })
}
function patchWg(p: Partial<WireGuardSpec>) {
  patch({ wireguard: { ...(v.value.wireguard ?? {}), ...p } })
}
function patchMux(p: Partial<MuxSpec>) {
  patch({ mux: { enabled: false, ...(v.value.mux ?? {}), ...p } })
}
function patchShadowTls(p: Partial<ShadowTLSSpec> | null) {
  patch({ shadow_tls: p === null ? null : { ...(v.value.shadow_tls ?? {}), ...p } })
}

function setProtocol(id: string) {
  const p = protocols.value.find((x) => x.id === id)
  const next: ProxySpec = { ...emptyProxySpec(id), server: v.value.server, port: v.value.port }
  if (p?.requires_tls) next.tls = { type: 'tls' }
  if (id === 'shadowsocks') next.method = reg.value?.ss_methods[0]
  emit('update:modelValue', next)
}

function transportValue(name: string): string | number | null {
  const x = (v.value.transport as unknown as Record<string, unknown>)[name]
  return typeof x === 'string' || typeof x === 'number' ? x : null
}
function setTransportField(f: CapFieldSpec, x: string | number | null) {
  patchTransport({ [f.name]: x === '' || x === null ? undefined : x } as Partial<TransportSpec>)
}

function extraValue(key: keyof ProxySpec): unknown {
  return v.value[key]
}

/** Secret inputs: masked values render as an empty field with an "unchanged" placeholder. */
function secretValue(x: string | undefined): string {
  return x === MASK ? '' : (x ?? '')
}
function secretPlaceholder(x: string | undefined): string {
  return x === MASK ? t('common.unchangedSecret') : ''
}

const wgReserved = computed(() => (v.value.wireguard?.reserved ?? []).map(String))
function setReserved(list: string[]) {
  const nums = list.map((s) => Number.parseInt(s, 10)).filter((n) => Number.isFinite(n) && n >= 0 && n <= 255)
  patchWg({ reserved: nums.length ? nums : undefined })
}
</script>

<template>
  <div class="m-panel flex w-full flex-col gap-3 bg-surface-2 p-3">
    <!-- registry unavailable: raw JSON keeps the editor usable without guessing capabilities -->
    <template v-if="!wireguard && !reg">
      <NAlert type="warning" :show-icon="false" class="text-[12.5px]">{{ t('netc.proxy.registryUnavailable') }}</NAlert>
      <JsonEditor :model-value="v" expect="object" :rows="10" :readonly="disabled" @update:model-value="(x) => x && emit('update:modelValue', x as ProxySpec)" />
    </template>

    <template v-else>
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-[160px_1fr_110px]">
        <Labeled v-if="!wireguard" :label="t('netc.proxy.protocol')" required>
          <NSelect
            size="small"
            :value="v.protocol || null"
            :options="protocols.map((p) => ({ label: p.name, value: p.id }))"
            :disabled="disabled"
            :placeholder="t('common.pickPlaceholder')"
            @update:value="setProtocol"
          />
        </Labeled>
        <Labeled :label="t('netc.proxy.server')" required :class="wireguard ? 'col-span-2 sm:col-span-2' : 'col-span-2 sm:col-span-1'">
          <NInput size="small" :value="v.server" :disabled="disabled" placeholder="example.com" @update:value="(x: string) => patch({ server: x.trim() })" />
        </Labeled>
        <Labeled :label="t('netc.proxy.port')" required>
          <NInputNumber size="small" :value="v.port || null" :min="1" :max="65535" :disabled="disabled" @update:value="(x: number | null) => patch({ port: x ?? 0 })" />
        </Labeled>
      </div>

      <!-- WireGuard -->
      <template v-if="wireguard">
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Labeled :label="t('netc.proxy.wgPrivateKey')" required>
            <NInput
              size="small"
              type="password"
              show-password-on="click"
              class="mono"
              :value="secretValue(v.wireguard?.private_key)"
              :placeholder="secretPlaceholder(v.wireguard?.private_key)"
              :disabled="disabled"
              :input-props="{ autocomplete: 'off' }"
              @update:value="(x: string) => patchWg({ private_key: x || (v.wireguard?.private_key === MASK ? MASK : undefined) })"
            />
          </Labeled>
          <Labeled :label="t('netc.proxy.wgPeerPublicKey')" required>
            <NInput size="small" class="mono" :value="v.wireguard?.peer_public_key ?? ''" :disabled="disabled" @update:value="(x: string) => patchWg({ peer_public_key: x || undefined })" />
          </Labeled>
          <Labeled :label="t('netc.proxy.wgPresharedKey')">
            <NInput
              size="small"
              type="password"
              show-password-on="click"
              class="mono"
              :value="secretValue(v.wireguard?.preshared_key)"
              :placeholder="secretPlaceholder(v.wireguard?.preshared_key)"
              :disabled="disabled"
              :input-props="{ autocomplete: 'off' }"
              @update:value="(x: string) => patchWg({ preshared_key: x || undefined })"
            />
          </Labeled>
          <Labeled :label="t('netc.proxy.wgMtu')">
            <NInputNumber size="small" :value="v.wireguard?.mtu ?? null" :min="576" :max="9000" :disabled="disabled" placeholder="1420" @update:value="(x: number | null) => patchWg({ mtu: x ?? undefined })" />
          </Labeled>
          <Labeled :label="t('netc.proxy.wgAddress')" required>
            <TagsInput :model-value="v.wireguard?.address ?? []" cidr :disabled="disabled" @update:model-value="(x) => patchWg({ address: x })" />
          </Labeled>
          <Labeled :label="t('netc.proxy.wgAllowedIps')">
            <TagsInput :model-value="v.wireguard?.allowed_ips ?? []" cidr :disabled="disabled" @update:model-value="(x) => patchWg({ allowed_ips: x })" />
          </Labeled>
          <Labeled :label="t('netc.proxy.wgReserved')" :hint="t('netc.proxy.wgReservedHint')">
            <TagsInput :model-value="wgReserved" :disabled="disabled" @update:model-value="setReserved" />
          </Labeled>
          <Labeled :label="t('netc.proxy.wgKeepalive')">
            <NInputNumber size="small" :value="v.wireguard?.keepalive ?? null" :min="0" :disabled="disabled" @update:value="(x: number | null) => patchWg({ keepalive: x ?? undefined })" />
          </Labeled>
        </div>
      </template>

      <template v-else-if="proto">
        <!-- credentials -->
        <div v-if="auth.length" class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Labeled v-if="auth.includes('method')" :label="t('netc.proxy.method')" required>
            <NSelect size="small" :value="v.method ?? null" :options="(reg?.ss_methods ?? []).map((m) => ({ label: m, value: m }))" :disabled="disabled" @update:value="(x: string) => patch({ method: x })" />
          </Labeled>
          <Labeled v-if="auth.includes('username')" :label="t('netc.proxy.username')">
            <NInput size="small" :value="v.username ?? ''" :disabled="disabled" :input-props="{ autocomplete: 'off' }" @update:value="(x: string) => patch({ username: x || undefined })" />
          </Labeled>
          <Labeled v-if="auth.includes('uuid')" :label="t('netc.proxy.uuid')" required>
            <div class="flex gap-1.5">
              <NInput
                size="small"
                class="mono"
                :value="secretValue(v.uuid)"
                :placeholder="secretPlaceholder(v.uuid)"
                :disabled="disabled"
                :input-props="{ autocomplete: 'off' }"
                @update:value="(x: string) => patch({ uuid: x || (v.uuid === MASK ? MASK : undefined) })"
              />
              <NButton size="small" quaternary :disabled="disabled" :title="t('netc.proxy.generate')" @click="patch({ uuid: randomUUID() })">
                <template #icon><Dices :size="14" /></template>
              </NButton>
            </div>
          </Labeled>
          <Labeled v-if="auth.includes('password')" :label="t('netc.proxy.password')" required>
            <div class="flex gap-1.5">
              <NInput
                size="small"
                type="password"
                show-password-on="click"
                :value="secretValue(v.password)"
                :placeholder="secretPlaceholder(v.password)"
                :disabled="disabled"
                :input-props="{ autocomplete: 'new-password' }"
                @update:value="(x: string) => patch({ password: x || (v.password === MASK ? MASK : undefined) })"
              />
              <NButton size="small" quaternary :disabled="disabled" :title="t('netc.proxy.generate')" @click="patch({ password: randomSecret() })">
                <template #icon><Dices :size="14" /></template>
              </NButton>
            </div>
          </Labeled>
        </div>

        <!-- protocol specific client settings -->
        <div v-if="extras.length" class="grid grid-cols-2 gap-3 sm:grid-cols-3">
          <Labeled v-for="f in extras" :key="f.name" :label="capLabel(f.name)" :hint="capHelp(f.help)">
            <NSwitch v-if="f.type === 'bool'" :value="!!extraValue(f.key)" :disabled="disabled" @update:value="(x: boolean) => patch({ [f.key]: x || undefined })" />
            <NSelect
              v-else-if="f.type === 'enum'"
              size="small"
              clearable
              :value="(extraValue(f.key) as string | undefined) ?? null"
              :options="(f.enum ?? []).map((e) => ({ label: e || t('common.none'), value: e }))"
              :disabled="disabled"
              @update:value="(x: string | null) => patch({ [f.key]: x || undefined })"
            />
            <NInputNumber
              v-else-if="f.type === 'int'"
              size="small"
              :value="(extraValue(f.key) as number | undefined) ?? null"
              :min="0"
              :disabled="disabled"
              @update:value="(x: number | null) => patch({ [f.key]: x ?? undefined })"
            />
            <NInput
              v-else
              size="small"
              :value="(extraValue(f.key) as string | undefined) ?? ''"
              :disabled="disabled"
              @update:value="(x: string) => patch({ [f.key]: x || undefined })"
            />
          </Labeled>
          <Labeled v-if="extras.some((f) => f.key === 'ports')" :label="t('netc.proxy.hopInterval')">
            <NInputNumber size="small" :value="v.hop_interval_sec ?? null" :min="0" :disabled="disabled" @update:value="(x: number | null) => patch({ hop_interval_sec: x ?? undefined })" />
          </Labeled>
        </div>

        <!-- transport -->
        <div v-if="transports.length > 1 || transportDef?.fields?.length" class="grid grid-cols-2 gap-3 sm:grid-cols-3">
          <Labeled :label="t('netc.proxy.transport')">
            <NSelect
              size="small"
              :value="v.transport.type || 'raw'"
              :options="transports.map((x) => ({ label: x.name, value: x.id }))"
              :disabled="disabled"
              @update:value="(x: string) => patch({ transport: { type: x } })"
            />
          </Labeled>
          <Labeled v-for="f in transportDef?.fields ?? []" :key="f.name" :label="capLabel(f.name)" :required="f.required">
            <NSelect
              v-if="f.type === 'enum'"
              size="small"
              :value="(transportValue(f.name) as string | null) ?? (f.default as string | undefined) ?? null"
              :options="(f.enum ?? []).map((e) => ({ label: e, value: e }))"
              :disabled="disabled"
              @update:value="(x: string) => setTransportField(f, x)"
            />
            <NInputNumber
              v-else-if="f.type === 'int'"
              size="small"
              :value="(transportValue(f.name) as number | null) ?? null"
              :min="0"
              :disabled="disabled"
              @update:value="(x: number | null) => setTransportField(f, x)"
            />
            <NInput
              v-else
              size="small"
              :value="(transportValue(f.name) as string | null) ?? ''"
              :placeholder="typeof f.default === 'string' ? f.default : ''"
              :disabled="disabled"
              @update:value="(x: string) => setTransportField(f, x)"
            />
          </Labeled>
        </div>

        <!-- security -->
        <div v-if="securities.length" class="grid grid-cols-2 gap-3 sm:grid-cols-3">
          <Labeled :label="t('netc.proxy.security')">
            <NSelect
              size="small"
              :value="tlsType"
              :options="securities.map((s) => ({ label: s.name, value: s.id }))"
              :disabled="disabled"
              @update:value="(x: string) => patch({ tls: { type: x } })"
            />
          </Labeled>
          <template v-if="tlsType !== 'none'">
            <Labeled :label="t('netc.proxy.sni')">
              <NInput size="small" :value="v.tls.sni ?? ''" :disabled="disabled" @update:value="(x: string) => patchTls({ sni: x || undefined })" />
            </Labeled>
            <Labeled :label="t('netc.proxy.fingerprint')">
              <NSelect
                size="small"
                clearable
                :value="v.tls.fingerprint ?? null"
                :options="(reg?.fingerprints ?? []).map((f) => ({ label: f, value: f }))"
                :disabled="disabled"
                @update:value="(x: string | null) => patchTls({ fingerprint: x ?? undefined })"
              />
            </Labeled>
            <Labeled v-if="tlsType === 'tls'" :label="t('netc.proxy.alpn')">
              <TagsInput :model-value="v.tls.alpn ?? []" :disabled="disabled" @update:model-value="(x) => patchTls({ alpn: x })" />
            </Labeled>
            <Labeled v-if="tlsType === 'tls'" :label="t('netc.proxy.allowInsecure')" :hint="t('netc.proxy.allowInsecureHint')">
              <NSwitch :value="!!v.tls.allow_insecure" :disabled="disabled" @update:value="(x: boolean) => patchTls({ allow_insecure: x || undefined })" />
            </Labeled>
            <template v-if="tlsType === 'reality'">
              <Labeled :label="t('netc.proxy.realityPublicKey')" required class="col-span-2">
                <NInput size="small" class="mono" :value="v.tls.reality?.public_key ?? ''" :disabled="disabled" @update:value="(x: string) => patchReality('public_key', x)" />
              </Labeled>
              <Labeled :label="t('netc.proxy.realityShortId')">
                <NInput size="small" class="mono" :value="v.tls.reality?.short_id ?? ''" :disabled="disabled" @update:value="(x: string) => patchReality('short_id', x)" />
              </Labeled>
              <Labeled :label="t('netc.proxy.spiderX')">
                <NInput size="small" :value="v.tls.reality?.spider_x ?? ''" :disabled="disabled" placeholder="/" @update:value="(x: string) => patchReality('spider_x', x)" />
              </Labeled>
            </template>
          </template>
        </div>

        <!-- ShadowTLS wrapper (Shadowsocks on cores that support it) -->
        <div v-if="supportsShadowTLS(proto)" class="flex flex-col gap-2">
          <label class="flex items-center gap-2 text-[12.5px] text-ink-2">
            <NSwitch size="small" :value="!!v.shadow_tls" :disabled="disabled" @update:value="(x: boolean) => patchShadowTls(x ? {} : null)" />
            {{ t('netc.proxy.shadowTls') }}
          </label>
          <div v-if="v.shadow_tls" class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Labeled :label="t('netc.proxy.shadowTlsPassword')" required>
              <NInput size="small" type="password" show-password-on="click" :value="secretValue(v.shadow_tls.password)" :placeholder="secretPlaceholder(v.shadow_tls.password)" :disabled="disabled" @update:value="(x: string) => patchShadowTls({ password: x || undefined })" />
            </Labeled>
            <Labeled :label="t('netc.proxy.shadowTlsHandshake')" :hint="t('netc.proxy.shadowTlsHandshakeHint')">
              <NInput size="small" :value="v.shadow_tls.handshake ?? ''" :disabled="disabled" @update:value="(x: string) => patchShadowTls({ handshake: x || undefined })" />
            </Labeled>
          </div>
        </div>

        <!-- multiplex -->
        <div v-if="supportsMux(proto)" class="flex flex-col gap-2">
          <label class="flex items-center gap-2 text-[12.5px] text-ink-2">
            <NSwitch size="small" :value="!!v.mux?.enabled" :disabled="disabled" @update:value="(x: boolean) => patchMux({ enabled: x })" />
            {{ t('netc.proxy.mux') }}
          </label>
          <div v-if="v.mux?.enabled" class="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <Labeled :label="t('netc.proxy.muxProtocol')">
              <NSelect size="small" :value="v.mux.protocol ?? 'smux'" :options="['smux', 'yamux', 'h2mux'].map((x) => ({ label: x, value: x }))" :disabled="disabled" @update:value="(x: string) => patchMux({ protocol: x })" />
            </Labeled>
            <Labeled :label="t('netc.proxy.maxConnections')">
              <NInputNumber size="small" :value="v.mux.max_connections ?? null" :min="0" :disabled="disabled" @update:value="(x: number | null) => patchMux({ max_connections: x ?? undefined })" />
            </Labeled>
            <Labeled :label="t('netc.proxy.maxStreams')">
              <NInputNumber size="small" :value="v.mux.max_streams ?? null" :min="0" :disabled="disabled" @update:value="(x: number | null) => patchMux({ max_streams: x ?? undefined })" />
            </Labeled>
            <Labeled :label="t('netc.proxy.padding')">
              <NSwitch :value="!!v.mux.padding" :disabled="disabled" @update:value="(x: boolean) => patchMux({ padding: x || undefined })" />
            </Labeled>
          </div>
        </div>

        <label v-if="supportsUDP(proto)" class="flex items-center gap-2 text-[12.5px] text-ink-2">
          <NSwitch size="small" :value="!!v.udp" :disabled="disabled" @update:value="(x: boolean) => patch({ udp: x })" />
          {{ t('netc.proxy.udp') }}
        </label>
      </template>
      <div v-else-if="!wireguard" class="text-[12.5px] text-ink-3">{{ t('netc.proxy.pickProtocol') }}</div>
    </template>
  </div>
</template>
