<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { NInput, NSelect } from 'naive-ui'
import type { GroupFilter } from '@/api/types'
import { useCapabilityStore } from '@/stores/capabilities'
import { useMetaStore } from '@/stores/meta'
import { enumLabel } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'
import TagsInput from '@/components/resource/TagsInput.vue'
import Labeled from './Labeled.vue'
import { isValidFilterRegex } from '@/components/billing/groups'

// Dynamic selection filter (model.GroupFilter). `fields` limits which
// conditions are offered (e.g. external subscriptions only filter by name,
// region, protocol and tags).

type FilterKey = 'name_regex' | 'regions' | 'protocols' | 'tags' | 'server_ids' | 'types' | 'enabled' | 'healthy'

const props = withDefaults(
  defineProps<{
    modelValue: GroupFilter | null | undefined
    fields?: FilterKey[]
    disabled?: boolean
    regexError?: string
  }>(),
  {
    fields: () => ['name_regex', 'regions', 'protocols', 'tags', 'server_ids', 'types', 'enabled', 'healthy'],
    disabled: false,
  },
)
const emit = defineEmits<{ 'update:modelValue': [GroupFilter] }>()
const { t } = useI18n()
const caps = useCapabilityStore()
const metas = useMetaStore()

onMounted(() => {
  if (props.fields.includes('protocols')) void caps.loadProtocols().catch(() => null)
  if (props.fields.includes('types')) void metas.load().catch(() => null)
})

const v = computed<GroupFilter>(() => props.modelValue ?? {})
const has = (k: FilterKey) => props.fields.includes(k)

const protocolOptions = computed(() => (caps.protocols?.protocols ?? []).map((p) => ({ label: p.name, value: p.id })))
const typeOptions = computed(() =>
  (metas.metas.nodes?.fields.find((f) => f.name === 'type')?.enum ?? []).map((x) => ({ label: enumLabel(x), value: x })),
)
const triOptions = computed(() => [
  { label: t('netc.filter.yes'), value: 'true' },
  { label: t('netc.filter.no'), value: 'false' },
])

const regexInvalid = computed(() => (isValidFilterRegex(v.value.name_regex) ? '' : t('netc.filter.regexInvalid')))

function patch(p: Partial<GroupFilter>) {
  const next: GroupFilter = { ...v.value, ...p }
  for (const k of Object.keys(next) as (keyof GroupFilter)[]) {
    const val = next[k]
    if (val === undefined || val === null || val === '' || (Array.isArray(val) && !val.length)) delete next[k]
  }
  emit('update:modelValue', next)
}

const tri = (x: boolean | null | undefined) => (x === true ? 'true' : x === false ? 'false' : null)
const fromTri = (x: string | null) => (x === 'true' ? true : x === 'false' ? false : null)
</script>

<template>
  <div class="m-panel grid w-full grid-cols-1 gap-3 bg-surface-2 p-3 sm:grid-cols-2">
    <Labeled
      v-if="has('name_regex')"
      :label="t('netc.filter.nameRegex')"
      :hint="t('netc.filter.nameRegexHint')"
      :error="regexError || regexInvalid"
      class="sm:col-span-2"
    >
      <NInput
        size="small"
        class="mono"
        :value="v.name_regex ?? ''"
        :disabled="disabled"
        placeholder="(?i)hk|hong kong"
        @update:value="(x: string) => patch({ name_regex: x || undefined })"
      />
    </Labeled>
    <Labeled v-if="has('regions')" :label="t('netc.filter.regions')">
      <TagsInput :model-value="v.regions ?? []" :disabled="disabled" @update:model-value="(x) => patch({ regions: x })" />
    </Labeled>
    <Labeled v-if="has('tags')" :label="t('netc.filter.tags')">
      <TagsInput :model-value="v.tags ?? []" :disabled="disabled" @update:model-value="(x) => patch({ tags: x })" />
    </Labeled>
    <Labeled v-if="has('protocols')" :label="t('netc.filter.protocols')">
      <NSelect
        v-if="protocolOptions.length"
        size="small"
        multiple
        clearable
        :value="v.protocols ?? []"
        :options="protocolOptions"
        :disabled="disabled"
        @update:value="(x: string[]) => patch({ protocols: x })"
      />
      <TagsInput v-else :model-value="v.protocols ?? []" :disabled="disabled" @update:model-value="(x) => patch({ protocols: x })" />
    </Labeled>
    <Labeled v-if="has('types')" :label="t('netc.filter.types')">
      <NSelect
        v-if="typeOptions.length"
        size="small"
        multiple
        clearable
        :value="v.types ?? []"
        :options="typeOptions"
        :disabled="disabled"
        @update:value="(x: string[]) => patch({ types: x })"
      />
      <TagsInput v-else :model-value="v.types ?? []" :disabled="disabled" @update:model-value="(x) => patch({ types: x })" />
    </Labeled>
    <Labeled v-if="has('server_ids')" :label="t('netc.filter.servers')" class="sm:col-span-2">
      <RefSelect
        resource="servers"
        multiple
        size="small"
        :model-value="v.server_ids ?? []"
        :disabled="disabled"
        @update:model-value="(x) => patch({ server_ids: (x as string[] | null) ?? [] })"
      />
    </Labeled>
    <Labeled v-if="has('enabled')" :label="t('netc.filter.enabled')">
      <NSelect
        size="small"
        clearable
        :placeholder="t('netc.filter.any')"
        :value="tri(v.enabled)"
        :options="triOptions"
        :disabled="disabled"
        @update:value="(x: string | null) => patch({ enabled: fromTri(x) })"
      />
    </Labeled>
    <Labeled v-if="has('healthy')" :label="t('netc.filter.healthy')">
      <NSelect
        size="small"
        clearable
        :placeholder="t('netc.filter.any')"
        :value="tri(v.healthy)"
        :options="triOptions"
        :disabled="disabled"
        @update:value="(x: string | null) => patch({ healthy: fromTri(x) })"
      />
    </Labeled>
  </div>
</template>
