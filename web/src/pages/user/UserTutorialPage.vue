<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NButton, NCollapse, NCollapseItem, NTabPane, NTabs } from 'naive-ui'
import { ArrowRight, Download, Link2, Plug } from '@lucide/vue'
import PageHeader from '@/components/common/PageHeader.vue'
import { CLIENT_GUIDES, PLATFORMS, type Platform } from '@/components/user/clientLinks'

const { t } = useI18n()
const router = useRouter()

function detectPlatform(): Platform {
  const ua = typeof navigator !== 'undefined' ? navigator.userAgent : ''
  if (/iPhone|iPad|iPod/i.test(ua)) return 'ios'
  if (/Android/i.test(ua)) return 'android'
  if (/Mac OS X|Macintosh/i.test(ua)) return 'macos'
  if (/Linux/i.test(ua)) return 'linux'
  return 'windows'
}

const platform = ref<Platform>(detectPlatform())
const clients = computed(() => CLIENT_GUIDES.filter((c) => c.platforms.includes(platform.value)))

const steps = [
  { icon: Download, title: 'uc.tutorial.step1', body: 'uc.tutorial.step1Body' },
  { icon: Link2, title: 'uc.tutorial.step2', body: 'uc.tutorial.step2Body' },
  { icon: Plug, title: 'uc.tutorial.step3', body: 'uc.tutorial.step3Body' },
]
const faqs = ['1', '2', '3', '4']
</script>

<template>
  <div class="flex flex-col gap-6">
    <PageHeader :title="t('uc.tutorial.title')">
      <NButton type="primary" @click="router.push({ name: 'user-subscriptions' })">
        {{ t('uc.tutorial.goSubs') }}
        <template #icon><ArrowRight :size="15" /></template>
      </NButton>
    </PageHeader>

    <ol class="m-0 grid list-none grid-cols-1 gap-3 p-0 md:grid-cols-3">
      <li v-for="(s, i) in steps" :key="s.title" class="m-panel flex gap-3 p-4">
        <span class="num flex h-7 w-7 flex-none items-center justify-center rounded-full bg-brand-soft text-[13px] font-semibold text-brand-ink">
          {{ i + 1 }}
        </span>
        <div class="min-w-0">
          <div class="flex items-center gap-1.5 text-[14px] font-medium text-ink">
            <component :is="s.icon" :size="15" class="text-ink-3" />
            {{ t(s.title) }}
          </div>
          <p class="m-0 mt-1 text-[13px] text-ink-2">{{ t(s.body) }}</p>
        </div>
      </li>
    </ol>

    <section class="m-panel p-5">
      <h2 class="m-0 mb-2 text-[15px] font-semibold text-ink">{{ t('uc.tutorial.clients') }}</h2>
      <NTabs v-model:value="platform" type="line" size="small">
        <NTabPane v-for="p in PLATFORMS" :key="p" :name="p" :tab="t(`uc.tutorial.platform.${p}`)" />
      </NTabs>
      <ul class="m-0 mt-3 grid list-none grid-cols-1 gap-3 p-0 sm:grid-cols-2 lg:grid-cols-3">
        <li v-for="c in clients" :key="c.name" class="rounded-md border border-line p-4">
          <div class="text-[14px] font-medium text-ink">{{ c.name }}</div>
          <div class="mt-1 text-[12px] text-ink-3">
            {{ t('uc.tutorial.formatLabel') }}
            <span class="mono text-ink-2">{{ c.format }}</span>
          </div>
          <div class="mt-3 flex flex-wrap items-center gap-3 text-[12.5px]">
            <a v-if="c.homepage" :href="c.homepage" target="_blank" rel="noopener noreferrer" class="m-link">
              {{ t('uc.tutorial.homepage') }}
            </a>
            <span v-if="c.appStore" class="text-ink-3">{{ t('uc.tutorial.appStore') }}</span>
          </div>
        </li>
      </ul>
    </section>

    <section class="m-panel p-5">
      <h2 class="m-0 mb-3 text-[15px] font-semibold text-ink">{{ t('uc.tutorial.faq') }}</h2>
      <NCollapse>
        <NCollapseItem v-for="q in faqs" :key="q" :title="t(`uc.tutorial.q${q}`)" :name="q">
          <p class="m-0 text-[13px] text-ink-2">{{ t(`uc.tutorial.a${q}`) }}</p>
        </NCollapseItem>
      </NCollapse>
    </section>
  </div>
</template>
