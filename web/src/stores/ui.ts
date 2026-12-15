import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { applyPalette, type ThemeMode } from '@/theme/palette'
import { i18n, setLocale, type Locale } from '@/i18n'

export type ThemePreference = ThemeMode | 'system'

const THEME_KEY = 'mahiru.theme'
const SIDER_KEY = 'mahiru.sider-collapsed'

function read(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function write(key: string, value: string): void {
  try {
    localStorage.setItem(key, value)
  } catch {
    // storage unavailable: the preference lasts for this tab only
  }
}

export const useUiStore = defineStore('ui', () => {
  const saved = read(THEME_KEY)
  const themePref = ref<ThemePreference>(saved === 'light' || saved === 'dark' || saved === 'system' ? saved : 'system')
  const systemDark = ref(false)
  const siderCollapsed = ref(read(SIDER_KEY) === '1')
  const mobileNavOpen = ref(false)

  if (typeof window !== 'undefined' && window.matchMedia) {
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    systemDark.value = mq.matches
    mq.addEventListener('change', (e) => {
      systemDark.value = e.matches
    })
  }

  const themeMode = computed<ThemeMode>(() =>
    themePref.value === 'system' ? (systemDark.value ? 'dark' : 'light') : themePref.value,
  )
  const isDark = computed(() => themeMode.value === 'dark')

  watch(
    themeMode,
    (m) => {
      if (typeof document !== 'undefined') applyPalette(m)
    },
    { immediate: true },
  )

  function setTheme(p: ThemePreference) {
    themePref.value = p
    write(THEME_KEY, p)
  }

  function toggleTheme() {
    setTheme(themeMode.value === 'dark' ? 'light' : 'dark')
  }

  const locale = computed<Locale>(() => i18n.global.locale.value as Locale)
  async function changeLocale(l: Locale): Promise<void> {
    await setLocale(l)
  }

  function toggleSider() {
    siderCollapsed.value = !siderCollapsed.value
    write(SIDER_KEY, siderCollapsed.value ? '1' : '0')
  }

  return {
    themePref,
    themeMode,
    isDark,
    setTheme,
    toggleTheme,
    locale,
    changeLocale,
    siderCollapsed,
    toggleSider,
    mobileNavOpen,
  }
})
