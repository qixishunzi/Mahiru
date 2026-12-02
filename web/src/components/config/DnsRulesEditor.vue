<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDropdown, NSelect } from 'naive-ui'
import { ArrowDown, ArrowUp, Plus, Trash2, X } from '@lucide/vue'
import type { DNSRuleSpec, RouteMatch } from '@/api/types'
import RefSelect from '@/components/resource/RefSelect.vue'
import TagsInput from '@/components/resource/TagsInput.vue'

// DNS routing rules: an ordered list of (match → server tag). Only the
// domain-oriented subset of RouteMatch applies to DNS queries.

const props = withDefaults(
  defineProps<{ modelValue: DNSRuleSpec[] | null | undefined; serverTags: string[]; disabled?: boolean }>(),
  { disabled: false },
)
const emit = defineEmits<{ 'update:modelValue': [DNSRuleSpec[]] }>()
const { t } = useI18n()

type MatchKey = 'domain' | 'domain_suffix' | 'domain_keyword' | 'domain_regex' | 'geosite' | 'rule_sets'
const KEYS: MatchKey[] = ['domain_suffix', 'domain', 'domain_keyword', 'domain_regex', 'geosite', 'rule_sets']

const list = computed<DNSRuleSpec[]>(() => props.modelValue ?? [])

function present(m: RouteMatch): MatchKey[] {
  return KEYS.filter((k) => m[k] !== undefined)
}

function emitList(next: DNSRuleSpec[]) {
  emit('update:modelValue', next)
}

function setMatch(i: number, key: MatchKey, v: string[] | undefined) {
  emitList(
    list.value.map((r, j) => {
      if (j !== i) return r
      const match: RouteMatch = { ...r.match }
      if (v === undefined) delete match[key]
      else match[key] = v
      return { ...r, match }
    }),
  )
}

function setServer(i: number, server: string) {
  emitList(list.value.map((r, j) => (j === i ? { ...r, server } : r)))
}

function add() {
  emitList([...list.value, { match: { domain_suffix: [] }, server: props.serverTags[0] ?? '' }])
}

function remove(i: number) {
  emitList(list.value.filter((_, j) => j !== i))
}

function move(i: number, d: -1 | 1) {
  const next = [...list.value]
  const j = i + d
  if (j < 0 || j >= next.length) return
  ;[next[i], next[j]] = [next[j]!, next[i]!]
  emitList(next)
}

const keyLabel = (k: MatchKey) => t(`dnsp.match.${k}`)
const serverOptions = computed(() => props.serverTags.filter(Boolean).map((s) => ({ label: s, value: s })))
const addOptions = (m: RouteMatch) =>
  KEYS.filter((k) => m[k] === undefined).map((k) => ({ key: k, label: keyLabel(k) }))
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div v-if="!list.length" class="rounded-md border border-dashed border-line px-3 py-4 text-center text-[12.5px] text-ink-3">
      {{ t('dnsp.noRules') }}
    </div>
    <div v-for="(r, i) in list" :key="i" class="rounded-md border border-line bg-surface p-3">
      <div class="mb-2 flex items-center justify-between gap-2">
        <span class="num text-[12px] font-medium text-ink-3">#{{ i + 1 }}</span>
        <div v-if="!disabled" class="flex items-center gap-0.5">
          <NButton size="tiny" quaternary :disabled="i === 0" :aria-label="t('dnsp.moveUp')" @click="move(i, -1)">
            <template #icon><ArrowUp :size="14" /></template>
          </NButton>
          <NButton size="tiny" quaternary :disabled="i === list.length - 1" :aria-label="t('dnsp.moveDown')" @click="move(i, 1)">
            <template #icon><ArrowDown :size="14" /></template>
          </NButton>
          <NButton size="tiny" quaternary type="error" :aria-label="t('common.remove')" @click="remove(i)">
            <template #icon><Trash2 :size="14" /></template>
          </NButton>
        </div>
      </div>
      <div class="flex flex-col gap-2">
        <div v-for="k in present(r.match)" :key="k" class="flex flex-col gap-1">
          <div class="flex items-center justify-between">
            <span class="text-[12px] text-ink-3">{{ keyLabel(k) }}</span>
            <button
              v-if="!disabled"
              type="button"
              class="inline-flex h-5 w-5 items-center justify-center rounded text-ink-3 hover:bg-surface-2 hover:text-ink"
              :aria-label="t('common.remove')"
              @click="setMatch(i, k, undefined)"
            >
              <X :size="12" />
            </button>
          </div>
          <RefSelect
            v-if="k === 'rule_sets'"
            resource="rule-sets"
            multiple
            size="small"
            :disabled="disabled"
            :model-value="r.match.rule_sets ?? []"
            @update:model-value="(v) => setMatch(i, 'rule_sets', (v as string[] | null) ?? [])"
          />
          <TagsInput v-else :model-value="r.match[k] ?? []" :disabled="disabled" @update:model-value="(v) => setMatch(i, k, v)" />
        </div>
        <NDropdown
          v-if="!disabled && addOptions(r.match).length"
          trigger="click"
          :options="addOptions(r.match)"
          @select="(k: MatchKey) => setMatch(i, k, [])"
        >
          <NButton size="tiny" dashed class="self-start">
            <template #icon><Plus :size="13" /></template>
            {{ t('dnsp.addCondition') }}
          </NButton>
        </NDropdown>
        <div class="flex items-center gap-2">
          <span class="flex-none text-[12px] text-ink-3">{{ t('dnsp.ruleServer') }}</span>
          <NSelect
            size="small"
            :value="r.server || null"
            :options="serverOptions"
            :disabled="disabled"
            :status="!r.server || !serverTags.includes(r.server) ? 'error' : undefined"
            filterable
            tag
            @update:value="(v: string) => setServer(i, v)"
          />
        </div>
      </div>
    </div>
    <NButton v-if="!disabled" size="small" secondary class="self-end" @click="add">
      <template #icon><Plus :size="14" /></template>
      {{ t('dnsp.addRule') }}
    </NButton>
  </div>
</template>
