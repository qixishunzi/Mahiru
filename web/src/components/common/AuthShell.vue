<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NButton, NDropdown } from 'naive-ui'
import { Languages, Moon, Sun } from '@lucide/vue'
import { useUiStore } from '@/stores/ui'
import { LOCALES, type Locale } from '@/i18n'
import BrandMark from './BrandMark.vue'

// Login, setup and invite pages: one card with the panel icon next to the
// title and the form below them.
withDefaults(defineProps<{ title: string; subtitle?: string; wide?: boolean }>(), { wide: false })
const { t } = useI18n()
const ui = useUiStore()
</script>

<template>
  <div class="m-auth relative flex min-h-screen items-center justify-center bg-bg px-4 py-16">
    <div class="absolute right-4 top-4 flex items-center gap-1">
      <NButton quaternary size="small" :aria-label="t('common.theme')" @click="ui.toggleTheme()">
        <template #icon>
          <Sun v-if="ui.isDark" :size="17" />
          <Moon v-else :size="17" />
        </template>
      </NButton>
      <NDropdown
        trigger="click"
        :options="LOCALES.map((l) => ({ key: l.value, label: l.label }))"
        @select="(k: string) => ui.changeLocale(k as Locale)"
      >
        <NButton quaternary size="small" :aria-label="t('common.language')">
          <template #icon><Languages :size="17" /></template>
        </NButton>
      </NDropdown>
    </div>
    <div class="w-full" :class="wide ? 'max-w-[560px]' : 'max-w-[380px]'">
      <div class="m-panel m-auth-card p-6 sm:p-7">
        <div class="mb-6 flex h-8 items-center justify-center gap-2">
          <BrandMark :size="30" class="!rounded-lg" />
          <h1 class="m-0 flex h-8 items-center text-[24px] font-semibold leading-none tracking-tight text-ink">{{ title }}</h1>
        </div>
        <p v-if="subtitle" class="m-0 -mt-3 mb-5 text-center text-[13px] text-ink-3">{{ subtitle }}</p>
        <slot />
      </div>
      <div v-if="$slots.footer" class="mt-5 text-center text-[12.5px] text-ink-3">
        <slot name="footer" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.m-auth {
  background-image:
    radial-gradient(circle at 15% 0%, var(--m-brand-softer), transparent 45%),
    radial-gradient(circle at 85% 100%, var(--m-brand-softer), transparent 45%);
}
.m-auth-card {
  box-shadow:
    0 1px 2px rgb(0 0 0 / 4%),
    0 12px 32px -12px rgb(0 0 0 / 12%);
}
</style>
