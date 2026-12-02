<script setup lang="ts">
import { computed } from 'vue'
import { useSystemStore } from '@/stores/system'

// The panel icon (系统 → 站点设置 → 面板图标; the built-in one by default).
withDefaults(defineProps<{ size?: number }>(), { size: 28 })
const system = useSystemStore()
const src = computed(() => iconUrl(system.info?.icon_version))
</script>

<script lang="ts">
/** Address of the panel icon; the version makes browsers fetch a new one. */
export function iconUrl(version: number | undefined | null): string {
  return `/branding/icon?v=${version ?? 0}`
}
</script>

<template>
  <img
    :src="src"
    :width="size"
    :height="size"
    alt=""
    aria-hidden="true"
    class="flex-none rounded-[7px] bg-white object-cover ring-1 ring-black/5"
    :style="{ width: `${size}px`, height: `${size}px` }"
  />
</template>
