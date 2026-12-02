<script setup lang="ts">
import { computed } from 'vue'
import type { Reference } from '@/api/types'
import { resourceLink } from '@/router/links'
import { resourceLabel } from '@/utils/labels'

const props = defineProps<{ refs: Reference[] }>()
const emit = defineEmits<{ navigate: [] }>()

const grouped = computed(() => {
  const map = new Map<string, Reference[]>()
  for (const r of props.refs) {
    const list = map.get(r.type) ?? []
    list.push(r)
    map.set(r.type, list)
  }
  return [...map.entries()]
})
</script>

<template>
  <div class="flex flex-col gap-3">
    <div v-for="[type, list] in grouped" :key="type">
      <div class="m-eyebrow mb-1">{{ resourceLabel(type) }} · {{ list.length }}</div>
      <ul class="m-0 flex list-none flex-col gap-1 p-0">
        <li v-for="r in list" :key="r.id" class="flex items-center justify-between gap-3 text-[13px]">
          <RouterLink :to="resourceLink(r.type, r.id)" class="m-link truncate" @click="emit('navigate')">
            {{ r.name || r.id }}
          </RouterLink>
          <span class="mono flex-none text-[11.5px] text-ink-3">{{ r.id }}</span>
        </li>
      </ul>
    </div>
  </div>
</template>
