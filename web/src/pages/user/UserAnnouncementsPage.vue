<script setup lang="ts">
import { nextTick, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { Pin } from '@lucide/vue'
import { ucApi } from '@/api/userCenter'
import { ANNOUNCEMENTS_READ } from '@/components/user/announcements'
import { useAsync } from '@/composables/useAsync'
import { formatDate } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'

const { t } = useI18n()
const route = useRoute()
const state = useAsync((s) => ucApi.announcements(s))

// Opening the page reads them all (the header's bell drops its dot); a link
// to one (#ann-<id>) scrolls to it.
watch(
  () => state.data.value,
  async (v) => {
    if (v?.some((a) => !a.read)) {
      void ucApi
        .readAnnouncements()
        .then(() => window.dispatchEvent(new Event(ANNOUNCEMENTS_READ)))
        .catch(() => null)
    }
    if (!v || !route.hash) return
    await nextTick()
    document.querySelector(route.hash)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  },
)
</script>

<template>
  <div>
    <PageHeader :title="t('uc.ann.title')" />
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.error.value"
      :empty="!!state.data.value && !state.data.value.length"
      :empty-title="t('uc.ann.empty')"
      empty-hint=""
      path="/api/v1/user/announcements"
      @retry="state.run"
    >
      <div class="flex flex-col gap-3">
        <article
          v-for="a in state.data.value ?? []"
          :id="`ann-${a.id}`"
          :key="a.id"
          class="m-panel scroll-mt-20 p-5"
          :class="route.hash === `#ann-${a.id}` ? 'ring-1 ring-brand' : ''"
        >
          <header class="mb-2 flex flex-wrap items-center gap-x-3 gap-y-1">
            <h2 class="m-0 text-[16px] font-semibold text-ink">{{ a.title }}</h2>
            <span v-if="a.pinned" class="inline-flex items-center gap-1 rounded bg-brand-soft px-1.5 py-0.5 text-[11.5px] text-brand-ink">
              <Pin :size="12" />{{ t('uc.ann.pinned') }}
            </span>
          </header>
          <div class="mb-3 flex flex-wrap gap-x-4 text-[12px] text-ink-3">
            <span>{{ t('uc.ann.published') }} <span class="num">{{ formatDate(a.published_at ?? a.created_at) }}</span></span>
            <span v-if="a.expires_at">{{ t('uc.ann.expires') }} <span class="num">{{ formatDate(a.expires_at) }}</span></span>
          </div>
          <!-- Content is shown as plain text (never rendered as HTML). -->
          <div class="m-prewrap text-[14px] leading-relaxed text-ink-2">{{ a.content }}</div>
        </article>
      </div>
    </AsyncState>
  </div>
</template>
