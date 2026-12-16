<script setup lang="ts">
import { computed, h, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDropdown, NTag, type DropdownOption } from 'naive-ui'
import {
  Braces,
  ChevronDown,
  Copy,
  CopyPlus,
  Download,
  Ellipsis,
  FileCode,
  FileCog,
  FileText,
  List,
  Monitor,
  MonitorSmartphone,
  QrCode,
  Smartphone,
} from '@lucide/vue'
import { copyText } from '@/utils/browser'
import { feedback } from '@/services/feedback'
import { formatDateTime } from '@/utils/format'
import { CLIENT_GUIDES, importLink } from '@/components/user/clientLinks'
import { clientIcon } from '@/components/user/clientIcons'

// One subscription: its link with copy, copy as a client's link, one-click
// import into an app and a menu with the subscription's actions.
export interface CardSubscription {
  id: string
  name: string
  /** what an importing client names the profile (username-name) */
  profile_name?: string
  url: string
  urls: Record<string, string> | null
  short_url?: string
  created_at?: string
  clients?: { id: string; name: string; format?: string }[] | null
  enabled?: boolean
  own_config?: boolean
}
const props = defineProps<{ sub: CardSubscription; subtitle?: string; menu: DropdownOption[] }>()
const emit = defineEmits<{ action: [key: string]; qr: [text: string] }>()
const { t } = useI18n()

const link = computed(() => props.sub.short_url || props.sub.url)

async function copy(text: string) {
  if (await copyText(text)) feedback.success(t('common.copied'))
  else feedback.error(t('common.copyFailed'))
}

const clients = computed(() => {
  if (props.sub.clients?.length) return props.sub.clients
  return Object.keys(props.sub.urls ?? {})
    .filter((k) => k !== 'auto' && k !== 'short')
    .map((id) => ({ id, name: CLIENT_GUIDES.find((g) => g.format === id)?.name ?? id, format: '' }))
})
const icon = (c: Component) => () => h(c, { size: 15, class: 'text-ink-3' })
// the kind of document a client gets
const FORMAT_ICON: Record<string, Component> = { yaml: FileCode, json: Braces, conf: FileText }
// the app's own icon, or the kind of document for plain node lists
const appIcon = (id: string, fallback: Component) => {
  const src = clientIcon(id)
  return src ? () => h('img', { src, alt: '', class: 'h-[18px] w-[18px] rounded-[5px] ring-1 ring-black/10' }) : icon(fallback)
}
const copyOptions = computed<DropdownOption[]>(() =>
  clients.value.map((c) => ({ key: c.id, label: c.name, icon: appIcon(c.id, FORMAT_ICON[c.format ?? ''] ?? List) })),
)
// where the app runs
function platformIcon(id: string): Component {
  const p = CLIENT_GUIDES.find((g) => g.format === id)?.platforms ?? []
  const desktop = p.some((x) => x === 'windows' || x === 'macos' || x === 'linux')
  const mobile = p.some((x) => x === 'android' || x === 'ios')
  return desktop && mobile ? MonitorSmartphone : mobile ? Smartphone : Monitor
}
function copyAs(id: string | number) {
  void copy(props.sub.urls?.[String(id)] ?? props.sub.url)
}

const imports = computed(() => {
  const served = new Set(clients.value.map((c) => c.id))
  const out: { key: string; label: string; href: string }[] = []
  for (const g of CLIENT_GUIDES) {
    if (!served.has(g.format) || out.some((x) => x.key === g.format)) continue
    const href = importLink(g.format, props.sub.urls?.[g.format] ?? props.sub.url, props.sub.profile_name || props.sub.name)
    if (href) out.push({ key: g.format, label: g.name, href })
  }
  return out
})
function openImport(key: string | number) {
  const target = imports.value.find((x) => x.key === key)
  if (target) window.location.href = target.href
}
</script>

<template>
  <article class="m-panel flex min-w-0 flex-col gap-3.5 p-5 transition-shadow hover:shadow-[0_6px_20px_-10px_rgb(0_0_0/0.18)]">
    <header class="flex items-start gap-3">
      <button
        type="button"
        class="flex h-11 w-11 flex-none items-center justify-center rounded-md bg-brand-softer text-brand transition-colors hover:bg-brand-soft"
        :aria-label="t('uc.subs.qr')"
        @click="emit('qr', link)"
      >
        <QrCode :size="20" />
      </button>
      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2">
          <h3 class="m-0 truncate text-[15.5px] font-semibold text-ink">{{ sub.name }}</h3>
          <NTag v-if="sub.own_config" size="tiny" type="info" :bordered="false">{{ t('sub.ownConfigBadge') }}</NTag>
          <NTag v-if="sub.enabled === false" size="tiny" :bordered="false">{{ t('uc.subs.disabled') }}</NTag>
        </div>
        <div class="flex items-center gap-1 text-[12.5px] text-ink-3">
          <FileCog :size="13" class="flex-none" />
          <span class="truncate">{{ subtitle || t('uc.tpl.useDefault') }}</span>
        </div>
      </div>
      <NDropdown v-if="menu.length" trigger="click" :options="menu" placement="bottom-end" @select="(k: string) => emit('action', k)">
        <NButton quaternary size="small" :aria-label="t('common.more')">
          <template #icon><Ellipsis :size="16" /></template>
        </NButton>
      </NDropdown>
    </header>

    <div class="flex items-center gap-2 rounded-md border border-line bg-surface-2 py-1.5 pl-3 pr-1.5">
      <span class="mono min-w-0 flex-1 truncate text-[12.5px] text-ink">{{ link }}</span>
      <NButton size="small" @click="copy(link)">
        <template #icon><Copy :size="14" /></template>
        {{ t('uc.subs.copy') }}
      </NButton>
    </div>

    <div class="grid grid-cols-2 gap-2">
      <NDropdown trigger="click" :options="copyOptions" placement="bottom-start" @select="copyAs">
        <NButton block>
          <template #icon><CopyPlus :size="15" /></template>
          {{ t('uc.subs.copyAs') }}
          <ChevronDown :size="14" class="ml-1" />
        </NButton>
      </NDropdown>
      <NDropdown
        trigger="click"
        :options="imports.map((x) => ({ key: x.key, label: x.label, icon: appIcon(x.key, platformIcon(x.key)) }))"
        placement="bottom-end"
        :disabled="!imports.length"
        @select="openImport"
      >
        <NButton block type="primary" :disabled="!imports.length">
          <template #icon><Download :size="15" /></template>
          {{ t('uc.subs.import') }}
          <ChevronDown :size="14" class="ml-1" />
        </NButton>
      </NDropdown>
    </div>

    <div v-if="sub.created_at" class="text-right text-[12px] text-ink-3">{{ formatDateTime(sub.created_at, false) }}</div>
  </article>
</template>
