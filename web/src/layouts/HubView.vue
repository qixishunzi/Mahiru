<script setup lang="ts">
import { computed, provide } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NTab, NTabs } from 'naive-ui'
import { useAuthStore } from '@/stores/auth'
import { findSection, permittedTabs } from './nav'
import { IN_HUB } from './hub'

// A sidebar section made of several pages: section title, tab bar (one route
// per tab, so every tab can be linked to) and the active page below.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const section = computed(() => findSection(route.matched.find((r) => r.meta.section)?.meta.section))
const tabs = computed(() => (section.value ? permittedTabs(section.value, auth.permissions) : []))
const active = computed(() => (typeof route.name === 'string' ? route.name : ''))

provide(IN_HUB, true)

function open(name: string) {
  if (name !== active.value) void router.push({ name })
}
</script>

<template>
  <div class="flex min-w-0 flex-col">
    <header v-if="section" class="mb-5">
      <h1 class="m-0 truncate text-[22px] font-semibold tracking-tight text-ink">{{ t(`nav.sections.${section.key}`) }}</h1>
      <NTabs
        v-if="tabs.length > 1"
        :value="active"
        type="line"
        class="mt-2.5"
        :tabs-padding="0"
        @update:value="open"
      >
        <NTab v-for="x in tabs" :key="x.route" :name="x.route" :tab="t(`nav.items.${x.key}`)" />
      </NTabs>
    </header>
    <RouterView v-slot="{ Component }">
      <component :is="Component" :key="route.path" />
    </RouterView>
  </div>
</template>
