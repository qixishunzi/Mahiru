<script setup lang="ts">
import { computed, h, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import {
  NButton,
  NDrawer,
  NDrawerContent,
  NDropdown,
  NMenu,
  NTooltip,
  type DropdownOption,
  type MenuOption,
} from 'naive-ui'
import {
  Check,
  Languages,
  LogOut,
  Menu as MenuIcon,
  MonitorSmartphone,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  ShieldCheck,
  Sun,
  UserRound,
} from '@lucide/vue'
import { locateRoute, visibleSections } from './nav'
import { useAuthStore } from '@/stores/auth'
import { useUiStore } from '@/stores/ui'
import { useSystemStore } from '@/stores/system'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { LOCALES, type Locale } from '@/i18n'
import { hasAny } from '@/utils/permission'
import BrandMark from '@/components/common/BrandMark.vue'
import AccountAvatar, { adminSelfAvatarUrl } from '@/components/common/AccountAvatar.vue'
import AsyncState from '@/components/common/AsyncState.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const ui = useUiStore()
const system = useSystemStore()
const { isMobile } = useBreakpoint()

const sections = computed(() => visibleSections(auth.permissions))

const menuOptions = computed<MenuOption[]>(() =>
  sections.value.map(({ section, route: entry }) => ({
    key: section.key,
    label: () => h(RouterLink, { to: { name: entry } }, () => t('nav.sections.' + section.key)),
    icon: () => h(section.icon, { size: 17, strokeWidth: 1.75 }),
  })),
)

const located = computed(() => locateRoute(typeof route.name === 'string' ? route.name : null))
const activeKey = computed(() => located.value?.section.key ?? route.meta.section ?? '')

const crumb = computed(() => {
  const loc = located.value
  const title = route.meta.title ? t(route.meta.title) : ''
  if (!loc) return { group: '', page: title }
  const group = t('nav.sections.' + loc.section.key)
  const page = loc.tab ? t('nav.items.' + loc.tab.key) : title
  // a single-page section (or a tab named like its section) shows the name once
  if (loc.tab && (loc.section.tabs.length === 1 || page === group)) return { group: '', page: group }
  return { group, page }
})

// Pages of one section share the hub (title + tab bar), which stays mounted while tabs change.
const viewKey = computed(() => {
  const top = route.matched[1]
  return top?.meta.section && route.matched.length > 2 ? top.path : route.path
})

const allowed = computed(() => {
  const perms = route.meta.perms
  return !perms || perms.length === 0 || hasAny(auth.permissions, perms)
})

watch(
  () => route.fullPath,
  () => {
    ui.mobileNavOpen = false
  },
)

const localeOptions = computed<DropdownOption[]>(() =>
  LOCALES.map((l) => ({
    key: l.value,
    label: l.label,
    icon: ui.locale === l.value ? () => h(Check, { size: 14, class: 'text-brand' }) : undefined,
  })),
)

const avatarSrc = computed(() => adminSelfAvatarUrl(auth.me?.avatar_version))

const userOptions = computed<DropdownOption[]>(() => [
  {
    key: 'header',
    type: 'render',
    render: () =>
      h('div', { class: 'flex items-center gap-2.5 px-3 pb-2 pt-1.5' }, [
        h(AccountAvatar, { username: auth.me?.username, src: avatarSrc.value, size: 34 }),
        h('div', { class: 'min-w-0' }, [
          h('div', { class: 'truncate text-[13px] font-medium text-ink' }, auth.me?.username ?? ''),
          h('div', { class: 'truncate text-[12px] text-ink-3' }, t('auth.roleAdmin')),
        ]),
      ]),
  },
  { type: 'divider', key: 'd0' },
  { key: 'profile', label: t('auth.profile'), icon: () => h(UserRound, { size: 15 }) },
  { key: 'totp', label: t('auth.twoFactor'), icon: () => h(ShieldCheck, { size: 15 }) },
  { key: 'sessions', label: t('auth.sessions'), icon: () => h(MonitorSmartphone, { size: 15 }) },
  { type: 'divider', key: 'd1' },
  { key: 'logout', label: t('auth.logout'), icon: () => h(LogOut, { size: 15 }) },
])

async function onUser(key: string) {
  if (key === 'logout') {
    try {
      await auth.logout()
    } finally {
      await router.push({ name: 'user-login', query: { switch: '1' } })
    }
  } else if (key === 'profile') {
    await router.push({ name: 'profile' })
  } else if (key === 'totp') {
    await router.push({ name: 'profile', hash: '#totp' })
  } else if (key === 'sessions') {
    await router.push({ name: 'profile', hash: '#sessions' })
  }
}
</script>

<template>
  <!-- the page itself scrolls (sticky sidebar and header): one scroller, so
       phones collapse their address bar and one swipe reaches the end -->
  <div class="flex min-h-screen bg-bg">
    <aside
      v-if="!isMobile"
      class="m-sider sticky top-0 h-screen flex-none overflow-y-auto overflow-x-hidden border-r border-line bg-surface transition-[width] duration-200"
      :style="{ width: ui.siderCollapsed ? '64px' : '232px' }"
    >
      <div
        class="flex h-14 items-center gap-2.5 border-b border-line"
        :class="ui.siderCollapsed ? 'justify-center px-0' : 'px-4'"
      >
        <BrandMark :size="26" />
        <div v-if="!ui.siderCollapsed" class="min-w-0">
          <div class="truncate text-[15px] font-semibold tracking-tight text-ink">{{ system.info?.name || t('app.brand') }}</div>
          <div class="m-eyebrow !text-[10px] leading-none">{{ t('app.adminConsole') }}</div>
        </div>
      </div>
      <NMenu
        :options="menuOptions"
        :value="activeKey"
        :collapsed="ui.siderCollapsed"
        :collapsed-width="64"
        :collapsed-icon-size="18"
        :indent="16"
        class="py-2"
      />
    </aside>

    <NDrawer v-if="isMobile" v-model:show="ui.mobileNavOpen" placement="left" :width="264">
      <NDrawerContent body-content-class="!p-0" :native-scrollbar="false">
        <div class="flex h-14 items-center gap-2.5 border-b border-line px-4">
          <BrandMark :size="26" />
          <div class="min-w-0">
            <div class="truncate text-[15px] font-semibold tracking-tight text-ink">{{ system.info?.name || t('app.brand') }}</div>
            <div class="m-eyebrow !text-[10px] leading-none">{{ t('app.adminConsole') }}</div>
          </div>
        </div>
        <NMenu :options="menuOptions" :value="activeKey" :indent="16" class="py-2" />
      </NDrawerContent>
    </NDrawer>

    <div class="flex min-w-0 flex-1 flex-col">
      <header class="sticky top-0 z-20 flex h-14 flex-none items-center gap-2 border-b border-line bg-surface px-3 md:px-5">
        <NButton
          v-if="isMobile"
          quaternary
          size="small"
          :aria-label="t('common.menu')"
          @click="ui.mobileNavOpen = true"
        >
          <template #icon><MenuIcon :size="18" /></template>
        </NButton>
        <NButton v-else quaternary size="small" :aria-label="t('common.collapse')" @click="ui.toggleSider()">
          <template #icon>
            <PanelLeftOpen v-if="ui.siderCollapsed" :size="17" />
            <PanelLeftClose v-else :size="17" />
          </template>
        </NButton>
        <div class="flex min-w-0 items-center gap-1.5 text-[13px]">
          <span v-if="crumb.group && !isMobile" class="text-ink-3">{{ crumb.group }}</span>
          <span v-if="crumb.group && !isMobile" class="text-ink-3">/</span>
          <span class="truncate font-medium text-ink">{{ crumb.page }}</span>
        </div>
        <div class="ml-auto flex items-center gap-1">
          <NTooltip>
            <template #trigger>
              <NButton quaternary size="small" :aria-label="t('common.theme')" @click="ui.toggleTheme()">
                <template #icon>
                  <Sun v-if="ui.isDark" :size="17" />
                  <Moon v-else :size="17" />
                </template>
              </NButton>
            </template>
            {{ ui.isDark ? t('common.themeLight') : t('common.themeDark') }}
          </NTooltip>
          <NDropdown :options="localeOptions" trigger="click" @select="(k: string) => ui.changeLocale(k as Locale)">
            <NButton quaternary size="small" :aria-label="t('common.language')">
              <template #icon><Languages :size="17" /></template>
            </NButton>
          </NDropdown>
          <NDropdown :options="userOptions" trigger="click" placement="bottom-end" @select="onUser">
            <NButton quaternary size="small" class="!px-2">
              <span class="flex items-center gap-2">
                <AccountAvatar :username="auth.me?.username" :src="avatarSrc" :size="24" icon-fallback />
                <span v-if="!isMobile" class="max-w-[120px] truncate text-[13px]">{{ auth.me?.username }}</span>
              </span>
            </NButton>
          </NDropdown>
        </div>
      </header>
      <main class="m-main flex-1">
        <!-- a comfortable reading width on large screens; graphs (topology / chain editor) use the room -->
        <div
          class="mx-auto w-full px-4 py-5 md:px-6 md:py-6"
          :class="route.name === 'topology' || route.name === 'chain-editor' ? 'max-w-[1800px]' : 'max-w-[1440px]'"
        >
          <RouterView v-if="allowed" v-slot="{ Component }">
            <component :is="Component" :key="viewKey" />
          </RouterView>
          <AsyncState
            v-else
            :empty="true"
            :empty-title="t('state.forbiddenTitle')"
            :empty-hint="t('state.forbiddenHint', { perm: (route.meta.perms ?? []).join(' / ') })"
          />
        </div>
      </main>
    </div>
  </div>
</template>

