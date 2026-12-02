<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NPopover } from 'naive-ui'
import type { UserOnline } from '@/api/types'

// "● 在线" next to a user's name; clicking it shows the nodes they use now
// with their connections, then their IPs (a popover, not a dialog).
defineProps<{ online: UserOnline }>()
const { t } = useI18n()
</script>

<template>
  <NPopover trigger="click" placement="bottom-start" :show-arrow="false" style="padding: 0">
    <template #trigger>
      <span
        role="button"
        tabindex="0"
        class="inline-flex flex-none cursor-pointer items-center gap-1 rounded px-1 text-[11.5px] text-ok hover:bg-ok-soft"
        @click.stop
        @keydown.enter.stop
      >
        <span class="m-online-dot h-1.5 w-1.5 rounded-full bg-ok" />{{ t('usr.online.on') }}
      </span>
    </template>
    <div class="flex min-w-[200px] max-w-[300px] flex-col gap-2 px-3 py-2.5 text-[12.5px]" @click.stop>
      <ul v-if="online.nodes?.length" class="m-0 flex list-none flex-col gap-1 p-0">
        <li v-for="n in online.nodes" :key="n.id" class="flex items-center gap-1.5">
          <span class="min-w-0 truncate text-ink">{{ n.name }}</span>
          <span v-if="n.server" class="flex-none rounded bg-surface-2 px-1 text-[11px] text-ink-3">{{ t('usr.online.serverTag') }}</span>
          <span class="text-ink-3">·</span>
          <span class="num flex-none text-ink-2">{{ t('usr.online.conns', { n: n.conns }) }}</span>
        </li>
      </ul>
      <div v-else class="num text-ink-2">{{ t('usr.online.conns', { n: online.conns }) }}</div>
      <div v-if="online.auto_until" class="text-[12px] text-warn">{{ t('autoLimit.active') }}</div>
      <div v-if="online.ips.length" class="border-t border-line pt-2">
        <div class="mb-0.5 text-[11.5px] text-ink-3">{{ t('usr.online.ipTitle') }}</div>
        <div v-for="ip in online.ips" :key="ip" class="mono text-[12px] text-ink-2">{{ ip }}</div>
      </div>
    </div>
  </NPopover>
</template>

<style scoped>
.m-online-dot {
  animation: m-online 2s ease-out infinite;
}
@keyframes m-online {
  0% {
    box-shadow: 0 0 0 0 color-mix(in srgb, var(--m-success) 60%, transparent);
  }
  100% {
    box-shadow: 0 0 0 5px transparent;
  }
}
</style>
