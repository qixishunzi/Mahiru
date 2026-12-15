<script lang="ts">
export function adminSelfAvatarUrl(version?: number | null): string | null {
  return version && version > 0 ? `/api/v1/admin/auth/avatar?v=${version}` : null
}

export function userSelfAvatarUrl(version?: number | null): string | null {
  return version && version > 0 ? `/api/v1/user/avatar?v=${version}` : null
}

export function adminEntityAvatarUrl(kind: 'admin' | 'user', id?: string | null, version?: number | null): string | null {
  return id && version && version > 0 ? `/api/v1/admin/avatars/${kind}/${encodeURIComponent(id)}?v=${version}` : null
}
</script>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { UserRound } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    username?: string | null
    src?: string | null
    size?: number
    /** Render a person icon instead of an initial letter when no custom avatar is set. */
    iconFallback?: boolean
  }>(),
  { username: '', src: null, size: 32, iconFallback: false },
)

const failed = ref(false)
watch(
  () => props.src,
  () => {
    failed.value = false
  },
)

const showImg = computed(() => !!props.src && !failed.value)
const initial = computed(() => (props.username || '').trim().slice(0, 1).toUpperCase())
const boxStyle = computed(() => ({
  width: `${props.size}px`,
  height: `${props.size}px`,
  fontSize: `${Math.max(11, Math.round(props.size * 0.42))}px`,
}))
const iconSize = computed(() => Math.max(13, Math.round(props.size * 0.56)))
</script>

<template>
  <span
    class="inline-flex shrink-0 select-none items-center justify-center overflow-hidden rounded-full bg-brand-soft font-semibold text-brand-ink"
    :style="boxStyle"
  >
    <img
      v-if="showImg"
      :src="src!"
      alt=""
      class="h-full w-full rounded-full object-cover ring-1 ring-black/10 dark:ring-white/15"
      @error="failed = true"
    />
    <UserRound v-else-if="iconFallback || !initial" :size="iconSize" />
    <span v-else class="leading-none">{{ initial }}</span>
  </span>
</template>
