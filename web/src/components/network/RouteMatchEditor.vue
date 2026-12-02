<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDropdown, NSelect } from 'naive-ui'
import { Plus, X } from '@lucide/vue'
import type { RouteMatch } from '@/api/types'
import RefSelect from '@/components/resource/RefSelect.vue'
import TagsInput from '@/components/resource/TagsInput.vue'

// Compact editor for model.RouteMatch: only the conditions in use are shown,
// further conditions are added from a menu. All non-empty conditions must
// match (AND); list conditions match when any element matches.

type Key = keyof RouteMatch
type Kind = 'tags' | 'cidrs' | 'ref' | 'ip_version' | 'network' | 'asn'

const FIELDS: { key: Key; kind: Kind; ref?: string }[] = [
  { key: 'domain', kind: 'tags' },
  { key: 'domain_suffix', kind: 'tags' },
  { key: 'domain_keyword', kind: 'tags' },
  { key: 'domain_regex', kind: 'tags' },
  { key: 'geosite', kind: 'tags' },
  { key: 'ip_cidr', kind: 'cidrs' },
  { key: 'geoip', kind: 'tags' },
  { key: 'asn', kind: 'asn' },
  { key: 'ip_version', kind: 'ip_version' },
  { key: 'network', kind: 'network' },
  { key: 'port', kind: 'tags' },
  { key: 'source_ip', kind: 'cidrs' },
  { key: 'source_port', kind: 'tags' },
  { key: 'protocol', kind: 'tags' },
  { key: 'inbound_tags', kind: 'tags' },
  { key: 'users', kind: 'ref', ref: 'users' },
  { key: 'rule_sets', kind: 'ref', ref: 'rule-sets' },
]

const props = withDefaults(defineProps<{ modelValue: RouteMatch | null | undefined; disabled?: boolean }>(), {
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [RouteMatch] }>()
const { t } = useI18n()

const v = computed<RouteMatch>(() => props.modelValue ?? {})
const added = ref<Key[]>([])

function isSet(k: Key): boolean {
  const x = v.value[k]
  return Array.isArray(x) ? x.length > 0 : x !== undefined && x !== null && x !== '' && x !== 0
}

const active = computed(() => FIELDS.filter((f) => isSet(f.key) || added.value.includes(f.key)))
const menu = computed(() =>
  FIELDS.filter((f) => !active.value.includes(f)).map((f) => ({ key: f.key, label: t(`netc.match.${f.key}`) })),
)

function patch(k: Key, value: unknown) {
  const next: Record<string, unknown> = { ...v.value }
  if (value === undefined || value === null || value === '' || (Array.isArray(value) && value.length === 0)) delete next[k]
  else next[k] = value
  emit('update:modelValue', next as RouteMatch)
}

function removeKey(k: Key) {
  added.value = added.value.filter((x) => x !== k)
  patch(k, undefined)
}

function asStrings(k: Key): string[] {
  const x = v.value[k]
  return Array.isArray(x) ? x.map(String) : []
}

function setAsn(list: string[]) {
  const nums = list.map((s) => Number.parseInt(s.replace(/^AS/i, ''), 10)).filter((n) => Number.isFinite(n) && n > 0)
  patch('asn', nums)
}
</script>

<template>
  <div class="m-panel flex w-full flex-col gap-2 bg-surface-2 p-3">
    <div v-if="!active.length" class="text-[12.5px] text-ink-3">{{ t('netc.match.empty') }}</div>
    <div v-for="f in active" :key="f.key" class="grid grid-cols-[120px_1fr_auto] items-start gap-2">
      <span class="pt-1.5 text-[12px] text-ink-2">{{ t(`netc.match.${f.key}`) }}</span>
      <TagsInput v-if="f.kind === 'tags'" :model-value="asStrings(f.key)" :disabled="disabled" @update:model-value="(x) => patch(f.key, x)" />
      <TagsInput v-else-if="f.kind === 'cidrs'" :model-value="asStrings(f.key)" cidr :disabled="disabled" @update:model-value="(x) => patch(f.key, x)" />
      <TagsInput v-else-if="f.kind === 'asn'" :model-value="asStrings('asn')" :disabled="disabled" @update:model-value="setAsn" />
      <RefSelect
        v-else-if="f.kind === 'ref' && f.ref"
        :resource="f.ref"
        multiple
        size="small"
        :model-value="asStrings(f.key)"
        :disabled="disabled"
        @update:model-value="(x) => patch(f.key, x)"
      />
      <NSelect
        v-else-if="f.kind === 'ip_version'"
        size="small"
        clearable
        :value="v.ip_version ?? null"
        :options="[
          { label: 'IPv4', value: 4 },
          { label: 'IPv6', value: 6 },
        ]"
        :disabled="disabled"
        @update:value="(x: number | null) => patch('ip_version', x)"
      />
      <NSelect
        v-else-if="f.kind === 'network'"
        size="small"
        clearable
        :value="v.network ?? null"
        :options="[
          { label: 'TCP', value: 'tcp' },
          { label: 'UDP', value: 'udp' },
        ]"
        :disabled="disabled"
        @update:value="(x: string | null) => patch('network', x)"
      />
      <NButton size="tiny" quaternary :disabled="disabled" :aria-label="t('common.remove')" class="mt-1" @click="removeKey(f.key)">
        <template #icon><X :size="14" /></template>
      </NButton>
    </div>
    <div>
      <NDropdown trigger="click" :options="menu" scrollable :disabled="disabled" @select="(k: Key) => added.push(k)">
        <NButton size="tiny" secondary :disabled="disabled || !menu.length">
          <template #icon><Plus :size="13" /></template>
          {{ t('netc.match.add') }}
        </NButton>
      </NDropdown>
    </div>
  </div>
</template>
