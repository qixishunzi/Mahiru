<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NButton } from 'naive-ui'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const inAdmin = computed(() => route.path.startsWith('/admin'))
const home = computed(() => (inAdmin.value ? { name: 'dashboard' } : { path: '/' }))
</script>

<template>
  <div class="flex min-h-[60vh] flex-col items-center justify-center px-4 text-center">
    <div class="num text-[64px] font-semibold leading-none tracking-tight text-brand">404</div>
    <h1 class="m-0 mt-4 text-[20px] font-semibold text-ink">{{ t('state.notFoundTitle') }}</h1>
    <p class="m-0 mt-2 max-w-md text-[13.5px] text-ink-3">{{ t('state.notFoundHint') }}</p>
    <p class="mono m-0 mt-2 max-w-md break-all text-[12px] text-ink-3">{{ route.fullPath }}</p>
    <div class="mt-6 flex gap-2">
      <NButton @click="router.back()">{{ t('common.goBack') }}</NButton>
      <NButton type="primary" @click="router.push(home)">{{ t('common.goHome') }}</NButton>
    </div>
  </div>
</template>
