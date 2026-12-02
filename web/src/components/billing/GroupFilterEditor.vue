<script setup lang="ts">
import { computed, onMounted, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect } from 'naive-ui'
import type { GroupFilter } from '@/api/types'
import { useCapabilityStore } from '@/stores/capabilities'
import { enumLabel } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'
import TagsInput from '@/components/resource/TagsInput.vue'
import { NODE_TYPES } from './groups'

// Dynamic node selection for a proxy group (model.GroupFilter).
const props = withDefaults(defineProps<{ modelValue: GroupFilter | null | undefined; disabled?: boolean }>(), { disabled: false })
const emit = defineEmits<{ 'update:modelValue': [GroupFilter] }>()
const { t } = useI18n()
const caps = useCapabilityStore()

const f = computed<GroupFilter>(() => props.modelValue ?? {})
function set(patch: Partial<GroupFilter>) {
  const next: GroupFilter = { ...f.value, ...patch }
  for (const k of Object.keys(next) as (keyof GroupFilter)[]) {
    const v = next[k]
    if (v === undefined || v === '' || (Array.isArray(v) && !v.length)) delete next[k]
  }
  emit('update:modelValue', next)
}

// Protocol ids come from the capability registry when it is reachable.
const protocols = shallowRef<string[]>([])
onMounted(async () => {
  try {
    protocols.value = (await caps.loadProtocols()).protocols.map((p) => p.id)
  } catch {
    protocols.value = []
  }
})
const protocolOptions = computed(() => {
  const ids = new Set([...protocols.value, ...(f.value.protocols ?? [])])
  return [...ids].map((p) => ({ label: p, value: p }))
})

const triOptions = computed(() => [
  { label: t('tpl.filter.any'), value: 'any' },
  { label: t('tpl.filter.yes'), value: 'yes' },
  { label: t('tpl.filter.no'), value: 'no' },
])
const tri = (v: boolean | null | undefined) => (v === true ? 'yes' : v === false ? 'no' : 'any')
const fromTri = (v: string) => (v === 'yes' ? true : v === 'no' ? false : undefined)

const regexError = computed(() => {
  const r = f.value.name_regex
  if (!r) return false
  try {
    new RegExp(r)
    return false
  } catch {
    return true
  }
})
</script>

<template>
  <div class="grid w-full grid-cols-1 gap-x-4 gap-y-3 md:grid-cols-2">
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.nameRegex') }}</span>
      <NInput
        size="small"
        class="mono"
        :value="f.name_regex ?? ''"
        :status="regexError ? 'error' : undefined"
        :disabled="disabled"
        placeholder="HK|SG"
        @update:value="(v: string) => set({ name_regex: v })"
      />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.regions') }}</span>
      <TagsInput :model-value="f.regions ?? []" :disabled="disabled" @update:model-value="(v) => set({ regions: v })" />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.protocols') }}</span>
      <NSelect
        size="small"
        multiple
        filterable
        tag
        :value="f.protocols ?? []"
        :options="protocolOptions"
        :disabled="disabled"
        @update:value="(v: string[]) => set({ protocols: v })"
      />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.types') }}</span>
      <NSelect
        size="small"
        multiple
        :value="f.types ?? []"
        :options="NODE_TYPES.map((v) => ({ label: enumLabel(v), value: v }))"
        :disabled="disabled"
        @update:value="(v: string[]) => set({ types: v })"
      />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.tags') }}</span>
      <TagsInput :model-value="f.tags ?? []" :disabled="disabled" @update:model-value="(v) => set({ tags: v })" />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.servers') }}</span>
      <RefSelect
        resource="servers"
        multiple
        size="small"
        :model-value="f.server_ids ?? []"
        :disabled="disabled"
        @update:model-value="(v) => set({ server_ids: Array.isArray(v) ? v : [] })"
      />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.enabled') }}</span>
      <NSelect
        size="small"
        :value="tri(f.enabled)"
        :options="triOptions"
        :disabled="disabled"
        @update:value="(v: string) => set({ enabled: fromTri(v) })"
      />
    </div>
    <div class="flex flex-col gap-1">
      <span class="text-[12px] text-ink-3">{{ t('tpl.filter.healthy') }}</span>
      <NSelect
        size="small"
        :value="tri(f.healthy)"
        :options="triOptions"
        :disabled="disabled"
        @update:value="(v: string) => set({ healthy: fromTri(v) })"
      />
    </div>
  </div>
</template>
