<script setup lang="ts">
import { computed, h, onMounted, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { NButton, NDrawer, NDrawerContent, NDropdown, NMenu, NTooltip, type DropdownOption, type MenuOption } from 'naive-ui'
import {
  ArrowLeftRight,
  Boxes,
  Check,
  FileCode,
  Import,
  Languages,
  LayoutDashboard,
  LogOut,
  Menu as MenuIcon,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Route,
  Rss,
  ScrollText,
  Sun,
  UserRound,
} from '@lucide/vue'
import { useUserAuthStore } from '@/stores/userAuth'
import { useUiStore } from '@/stores/ui'
import { useSystemStore } from '@/stores/system'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { LOCALES, type Locale } from '@/i18n'
import BrandMark from '@/components/common/BrandMark.vue'
import AccountAvatar, { userSelfAvatarUrl } from '@/components/common/AccountAvatar.vue'
import AnnouncementBell from '@/components/user/AnnouncementBell.vue'

// The user center has the administrator console's frame: a sidebar with
// icons (a drawer on phones) and a header with the page name and the
// account controls.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const ua = useUserAuthStore()
const ui = useUiStore()
const system = useSystemStore()
const { isMobile } = useBreakpoint()

onMounted(() => {
  void ua.loadSelfPermissions()
})
watch(
  () => route.fullPath,
  () => {
    ui.mobileNavOpen = false
  },
)

interface Item {
  name: string
  label: string
  icon: Component
}

const primary = computed<Item[]>(() => [
  { name: 'user-home', label: t('uc.nav.overview'), icon: LayoutDashboard },
  { name: 'user-nodes', label: t('uc.nav.nodes'), icon: Boxes },
  { name: 'user-subscriptions', label: t('uc.nav.subscriptions'), icon: Rss },
  { name: 'user-templates', label: t('uc.nav.templates'), icon: FileCode },
  { name: 'user-logs', label: t('uc.nav.logs'), icon: ScrollText },
])
// self-service pages: only what the plan grants
const selfService = computed<Item[]>(() => {
  const p = ua.selfPerms
  if (!p) return []
  const out: Item[] = []
  if (p.self_forward_quota > 0) out.push({ name: 'user-forward-rules', label: t('uc.nav.forwardRules'), icon: ArrowLeftRight })
  if (p.dedicated_exit && p.self_route_node_quota > 0) out.push({ name: 'user-exit-bindings', label: t('uc.nav.exitBindings'), icon: Route })
  if (p.external_import_quota > 0) out.push({ name: 'user-external-nodes', label: t('uc.nav.externalNodes'), icon: Import })
  return out
})
const account: Item = { name: 'user-profile', label: '', icon: UserRound }

const option = (i: Item): MenuOption => ({
  key: i.name,
  label: () => h(RouterLink, { to: { name: i.name } }, () => i.label),
  icon: () => h(i.icon, { size: 17, strokeWidth: 1.75 }),
})
const menuOptions = computed<MenuOption[]>(() => {
  const out: MenuOption[] = primary.value.map(option)
  if (selfService.value.length) {
    out.push({ type: 'divider', key: 'd-self' })
    out.push(...selfService.value.map(option))
  }
  out.push({ type: 'divider', key: 'd-account' })
  out.push(option({ ...account, label: t('uc.nav.profile') }))
  return out
})

/** Pages reached from another page highlight that page. */
const ACTIVE_ALIAS: Record<string, string> = {
  'user-announcements': 'user-home',
  'user-tutorial': 'user-subscriptions',
}
const activeName = computed(() => {
  const n = typeof route.name === 'string' ? route.name : ''
  return ACTIVE_ALIAS[n] ?? n
})
const pageTitle = computed(() => (route.meta.title ? t(route.meta.title as string) : ''))

const localeOptions = computed<DropdownOption[]>(() =>
  LOCALES.map((l) => ({
    key: l.value,
    label: l.label,
    icon: ui.locale === l.value ? () => h(Check, { size: 14, class: 'text-brand' }) : undefined,
  })),
)

const avatarSrc = computed(() => userSelfAvatarUrl(ua.user?.avatar_version))

const userOptions = computed<DropdownOption[]>(() => [
  {
    key: 'header',
    type: 'render',
    render: () =>
      h('div', { class: 'flex items-center gap-2.5 px-3 pb-2 pt-1.5' }, [
        h(AccountAvatar, { username: ua.user?.username, src: avatarSrc.value, size: 34 }),
        h('div', { class: 'min-w-0' }, [
          h('div', { class: 'truncate text-[13px] font-medium text-ink' }, ua.user?.username ?? ''),
          ua.user?.email ? h('div', { class: 'truncate text-[12px] text-ink-3' }, ua.user.email) : null,
        ]),
      ]),
  },
  { type: 'divider', key: 'd0' },
  { key: 'profile', label: t('uc.nav.profile'), icon: () => h(UserRound, { size: 15 }) },
  { type: 'divider', key: 'd1' },
  { key: 'logout', label: t('auth.logout'), icon: () => h(LogOut, { size: 15 }) },
])

async function onUser(key: string) {
  if (key === 'logout') {
    try {
      await ua.logout()
    } finally {
      await router.push({ name: 'user-login', query: { switch: '1' } })
    }
  } else if (key === 'profile') {
    await router.push({ name: 'user-profile' })
  }
}

const siteName = computed(() => system.info?.name || t('app.brand'))
</script>

<template>
  <div class="flex min-h-screen bg-bg">
    <aside
      v-if="!isMobile"
      class="sticky top-0 h-screen flex-none overflow-y-auto overflow-x-hidden border-r border-line bg-surface transition-[width] duration-200"
      :style="{ width: ui.siderCollapsed ? '64px' : '232px' }"
    >
      <div
        class="flex h-14 items-center gap-2.5 border-b border-line"
        :class="ui.siderCollapsed ? 'justify-center px-0' : 'px-4'"
      >
        <BrandMark :size="26" />
        <div v-if="!ui.siderCollapsed" class="min-w-0">
          <div class="truncate text-[15px] font-semibold tracking-tight text-ink">{{ siteName }}</div>
          <div class="m-eyebrow !text-[10px] leading-none">{{ t('app.userCenter') }}</div>
        </div>
      </div>
      <NMenu
        :options="menuOptions"
        :value="activeName"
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
            <div class="truncate text-[15px] font-semibold text-ink">{{ siteName }}</div>
            <div class="m-eyebrow !text-[10px] leading-none">{{ t('app.userCenter') }}</div>
          </div>
        </div>
        <NMenu :options="menuOptions" :value="activeName" :indent="16" class="py-2" />
      </NDrawerContent>
    </NDrawer>

    <div class="flex min-w-0 flex-1 flex-col">
      <header class="sticky top-0 z-20 flex h-14 flex-none items-center gap-2 border-b border-line bg-surface px-3 md:px-5">
        <NButton v-if="isMobile" quaternary size="small" :aria-label="t('common.menu')" @click="ui.mobileNavOpen = true">
          <template #icon><MenuIcon :size="18" /></template>
        </NButton>
        <NButton v-else quaternary size="small" :aria-label="t('common.collapse')" @click="ui.toggleSider()">
          <template #icon>
            <PanelLeftOpen v-if="ui.siderCollapsed" :size="17" />
            <PanelLeftClose v-else :size="17" />
          </template>
        </NButton>
        <span class="min-w-0 truncate text-[13px] font-medium text-ink">{{ pageTitle }}</span>
        <div class="ml-auto flex items-center gap-1">
          <AnnouncementBell />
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
          <NDropdown
            trigger="click"
            :options="localeOptions"
            @select="(k: string) => ui.changeLocale(k as Locale)"
          >
            <NButton quaternary size="small" :aria-label="t('common.language')">
              <template #icon><Languages :size="17" /></template>
            </NButton>
          </NDropdown>
          <NDropdown :options="userOptions" trigger="click" placement="bottom-end" @select="onUser">
            <NButton quaternary size="small" class="!px-2">
              <span class="flex items-center gap-2">
                <AccountAvatar :username="ua.user?.username" :src="avatarSrc" :size="24" icon-fallback />
                <span v-if="!isMobile" class="max-w-[120px] truncate text-[13px]">{{ ua.user?.username }}</span>
              </span>
            </NButton>
          </NDropdown>
        </div>
      </header>
      <main class="flex-1">
        <div class="mx-auto w-full max-w-[1280px] px-4 py-5 md:px-7 md:py-6">
          <RouterView v-slot="{ Component: page }">
            <component :is="page" :key="route.path" />
          </RouterView>
        </div>
      </main>
      <footer class="border-t border-line py-4 text-center text-[11.5px] text-ink-3">
        <span>{{ siteName }}</span>
        <span v-if="system.info?.version" class="num"> · {{ system.info.version }}</span>
      </footer>
    </div>
  </div>
</template>
