<script setup lang="ts">
import { computed, ref, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect } from 'naive-ui'
import { Braces, FileCog, FileText, FileCode } from '@lucide/vue'
import type { FileFormatInfo } from '@/api/templates'
import { buildTemplateFamilies } from './templateFamily'

// A subscription's templates. Usually one choice: templates of the same name
// ("分地区（Surge）", "分地区（Loon）", …) form one family, and picking it
// gives every client format that family's version (formats without one keep
// the default). 按客户端分别设置 shows one choice per format instead.
export interface ChoiceOption {
  id: string
  name: string
  format: string
  mine?: boolean
}
const props = defineProps<{ formats: FileFormatInfo[]; templates: ChoiceOption[] }>()
const choice = defineModel<Record<string, string>>({ required: true })
const { t } = useI18n()
const FORMAT_ICON: Record<string, Component> = { clash: FileCode, singbox: Braces }
const SHORT: Record<string, string> = { clash: 'Clash', singbox: 'sing-box', surge: 'Surge', loon: 'Loon', quanx: 'QX' }

const families = computed(() => buildTemplateFamilies(props.templates))
function pick(fam: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [f, x] of families.value.get(fam) ?? []) out[f] = x.id
  return out
}
const sameChoice = (a: Record<string, string>, b: Record<string, string>) => {
  const ka = Object.keys(a).filter((k) => a[k])
  const kb = Object.keys(b).filter((k) => b[k])
  return ka.length === kb.length && ka.every((k) => a[k] === b[k])
}
/** the family the current choice is, '' for the defaults, null when it is per client */
const current = computed<string | null>(() => {
  const ids = Object.values(choice.value).filter(Boolean)
  if (!ids.length) return ''
  for (const fam of families.value.keys()) {
    if (sameChoice(pick(fam), choice.value)) return fam
  }
  return null
})

const familyOptions = computed(() => [
  { label: t('uc.tpl.useDefault'), value: '' },
  ...[...families.value.entries()].map(([fam, byFormat]) => ({
    label: `${fam} · ${[...byFormat.keys()].map((f) => SHORT[f] ?? f).join(' / ')}`,
    value: fam,
  })),
])

// per client: one select per format
const perClient = ref(false)
watch(
  [() => props.templates.length, choice, current],
  () => {
    if (props.templates.length > 0 && current.value === null) perClient.value = true
  },
  { immediate: true },
)
const options = computed(() =>
  Object.fromEntries(
    props.formats.map((f) => [
      f.format,
      [
        { label: t('uc.tpl.useDefault'), value: '' },
        ...props.templates
          .filter((x) => x.format === f.format)
          .map((x) => ({ label: x.mine ? `${x.name} · ${t('uc.tpl.mine')}` : x.name, value: x.id })),
      ],
    ]),
  ),
)
function backToOne() {
  // keep the family containing the first chosen template
  const ids = Object.values(choice.value).filter(Boolean)
  const firstId = ids[0]
  let matchedFam: string | null = null
  if (firstId) {
    for (const [fam, byFormat] of families.value) {
      if ([...byFormat.values()].some((x) => x.id === firstId)) {
        matchedFam = fam
        break
      }
    }
  }
  choice.value = matchedFam ? pick(matchedFam) : {}
  perClient.value = false
}
</script>

<template>
  <div class="flex w-full flex-col gap-2">
    <div class="flex items-center gap-1.5 text-[13px] font-medium text-ink">
      <FileCog :size="14" class="text-ink-3" />
      {{ t('uc.subs.templates') }}
      <button
        type="button"
        class="m-link ml-auto text-[12.5px] font-normal"
        @click="perClient ? backToOne() : (perClient = true)"
      >
        {{ perClient ? t('uc.tpl.oneForAll') : t('uc.tpl.perClient') }}
      </button>
    </div>
    <NSelect
      v-if="!perClient"
      :consistent-menu-width="false"
      :value="current ?? ''"
      :options="familyOptions"
      @update:value="(v: string) => (choice = v ? pick(v) : {})"
    />
    <template v-else>
      <div v-for="f in formats" :key="f.format" class="flex items-center gap-3">
        <span class="flex w-28 flex-none items-center gap-1.5 truncate text-[13px] text-ink-2 sm:w-32">
          <component :is="FORMAT_ICON[f.format] ?? FileText" :size="14" class="text-ink-3" />
          {{ f.name }}
        </span>
        <NSelect
          class="min-w-0 flex-1"
          :consistent-menu-width="false"
          :value="choice[f.format] ?? ''"
          :options="options[f.format]"
          @update:value="(v: string) => (choice = { ...choice, [f.format]: v })"
        />
      </div>
    </template>
  </div>
</template>
