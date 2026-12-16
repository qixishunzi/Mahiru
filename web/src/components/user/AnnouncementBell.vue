<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { NButton, NPopover } from 'naive-ui'
import { Bell, Pin } from '@lucide/vue'
import type { Announcement } from '@/api/types'
import { ucApi } from '@/api/userCenter'
import { usePolling } from '@/composables/useAsync'
import { formatDateTime } from '@/utils/format'
import AppDialog from '@/components/common/AppDialog.vue'
import { ANNOUNCEMENTS_READ } from './announcements'

// 公告 in the user center's header: a bell with a red dot while something is
// unread, a small list when opened (opening marks them read), and a dialog
// for unread announcements the administrator marked 弹窗提醒.
const { t } = useI18n()
const list = ref<Announcement[]>([])
const open = ref(false)

async function load() {
  try {
    list.value = await ucApi.announcements()
  } catch {
    // the bell stays quiet when the list cannot be loaded
  }
}
void load()
usePolling(() => void load(), 300_000)
// the 公告 page read them all
const onRead = () => void load()
window.addEventListener(ANNOUNCEMENTS_READ, onRead)
onBeforeUnmount(() => window.removeEventListener(ANNOUNCEMENTS_READ, onRead))

const unread = computed(() => list.value.filter((a) => !a.read))
const popup = computed(() => list.value.find((a) => a.popup && !a.read) ?? null)

async function markRead(ids: string[]) {
  const targetIds = new Set(ids.filter((id) => list.value.some((a) => a.id === id && !a.read)))
  if (!targetIds.size) return
  list.value = list.value.map((a) => (targetIds.has(a.id) ? { ...a, read: true } : a))
  try {
    await ucApi.readAnnouncements([...targetIds])
  } catch {
    list.value = list.value.map((a) => (targetIds.has(a.id) ? { ...a, read: false } : a))
  }
}

// on narrow screens the panel can stick out past the screen's edge: once it
// is placed, it moves back in by what sticks out
const panelEl = ref<HTMLElement | null>(null)
const shift = ref(0)
function onShow(v: boolean) {
  shift.value = 0
  open.value = v
  if (!v) return
  const displayedNonPopup = list.value
    .slice(0, 8)
    .filter((a) => !a.read && !a.popup)
    .map((a) => a.id)
  void markRead(displayedNonPopup)
  setTimeout(() => {
    const r = panelEl.value?.getBoundingClientRect()
    if (!r) return
    if (r.left < 12) shift.value = Math.round(12 - r.left)
    else if (r.right > window.innerWidth - 12) shift.value = -Math.round(r.right - (window.innerWidth - 12))
  }, 220) // after the opening animation (it scales the panel)
}
</script>

<template>
  <NPopover trigger="click" placement="bottom-end" :show="open" raw :show-arrow="false" @update:show="onShow">
    <template #trigger>
      <span class="relative inline-flex">
        <NButton quaternary size="small" :aria-label="t('uc.nav.announcements')">
          <template #icon><Bell :size="17" /></template>
        </NButton>
        <span v-if="unread.length" class="m-bell-dot pointer-events-none" />
      </span>
    </template>
    <div ref="panelEl" class="m-bell-panel" :style="{ transform: `translateX(${shift}px)` }">
      <div class="flex items-center justify-between border-b border-line px-4 py-2.5">
        <span class="text-[13.5px] font-semibold text-ink">{{ t('uc.nav.announcements') }}</span>
        <RouterLink :to="{ name: 'user-announcements' }" class="m-link text-[12.5px]" @click="open = false">
          {{ t('uc.nav.viewAll') }}
        </RouterLink>
      </div>
      <div v-if="!list.length" class="px-4 py-8 text-center text-[12.5px] text-ink-3">{{ t('uc.nav.noNews') }}</div>
      <ul v-else class="m-0 max-h-[60vh] list-none divide-y divide-line overflow-y-auto p-0">
        <li v-for="a in list.slice(0, 8)" :key="a.id" class="px-4 py-3">
          <div class="flex items-center gap-1.5">
            <Pin v-if="a.pinned" :size="12" class="flex-none text-brand" />
            <span class="min-w-0 flex-1 truncate text-[13px] font-medium text-ink">{{ a.title }}</span>
          </div>
          <div class="mt-0.5 text-[11.5px] text-ink-3">{{ formatDateTime(a.published_at ?? a.created_at, false) }}</div>
          <p class="m-0 mt-1 line-clamp-3 whitespace-pre-wrap text-[12.5px] text-ink-2">{{ a.content }}</p>
        </li>
      </ul>
    </div>
  </NPopover>

  <AppDialog :show="!!popup" :title="popup?.title" :width="480" @update:show="(v: boolean) => !v && popup && markRead([popup.id])">
    <p class="m-0 whitespace-pre-wrap text-[13.5px] leading-relaxed text-ink">{{ popup?.content }}</p>
    <template #footer>
      <div class="flex justify-end">
        <NButton type="primary" @click="popup && markRead([popup.id])">{{ t('uc.nav.gotIt') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>

<style scoped>
.m-bell-dot {
  position: absolute;
  top: 3px;
  right: 3px;
  width: 8px;
  height: 8px;
  border-radius: 9999px;
  background: var(--m-danger, #d14343);
  box-shadow: 0 0 0 2px var(--m-surface);
}
.m-bell-panel {
  width: min(340px, calc(100vw - 24px));
  overflow: hidden;
  border: 1px solid var(--m-border);
  border-radius: 10px;
  background: var(--m-surface);
  box-shadow: 0 8px 28px rgba(0, 0, 0, 0.12);
}
</style>
