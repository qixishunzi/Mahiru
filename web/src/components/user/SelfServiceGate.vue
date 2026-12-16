<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NSpin } from 'naive-ui'
import { CircleAlert, Lock } from '@lucide/vue'
import type { UserSelfPermissions } from '@/api/types'
import { useUserAuthStore } from '@/stores/userAuth'
import MeterBar from '@/components/common/MeterBar.vue'

// Renders the slot only when the user's plans grant the feature; shows the
// quota (used / total) above it.
const props = defineProps<{
  granted: (p: UserSelfPermissions) => boolean
  used: (p: UserSelfPermissions) => number
  total: (p: UserSelfPermissions) => number
}>()
const { t } = useI18n()
const ua = useUserAuthStore()
const retrying = ref(false)

onMounted(() => {
  if (!ua.selfPerms) void ua.loadSelfPermissions()
})

async function retry() {
  if (retrying.value) return
  retrying.value = true
  try {
    await ua.loadSelfPermissions()
  } finally {
    retrying.value = false
  }
}

const perms = computed(() => ua.selfPerms)
const ok = computed(() => !!perms.value && props.granted(perms.value))
const used = computed(() => (perms.value ? props.used(perms.value) : 0))
const total = computed(() => (perms.value ? props.total(perms.value) : 0))
const full = computed(() => total.value > 0 && used.value >= total.value)
</script>

<template>
  <div v-if="ua.selfPermsError && !perms" class="m-panel flex flex-col items-center gap-3 px-4 py-14 text-center">
    <CircleAlert :size="24" class="text-bad" :stroke-width="1.6" />
    <div class="text-[14px] font-medium text-ink">{{ t('state.errorTitle') }}</div>
    <NButton size="small" secondary :loading="retrying" @click="retry">{{ t('common.retry') }}</NButton>
  </div>
  <div v-else-if="!perms" class="flex justify-center py-14"><NSpin size="small" /></div>
  <div v-else-if="!ok" class="m-panel flex flex-col items-center gap-2 px-4 py-14 text-center">
    <Lock :size="24" class="text-ink-3" :stroke-width="1.6" />
    <div class="text-[14px] font-medium text-ink">{{ t('uc.self.notGranted') }}</div>
    <div class="max-w-md text-[12.5px] text-ink-3">{{ t('uc.self.notGrantedHint') }}</div>
  </div>
  <div v-else class="flex flex-col gap-4">
    <div class="m-panel flex flex-wrap items-center gap-4 px-4 py-3">
      <span class="text-[13px] text-ink-2">{{ t('uc.self.quota', { used, total }) }}</span>
      <MeterBar :value="total ? (used / total) * 100 : 0" :show-label="false" width="200px" />
      <span v-if="full" class="text-[12.5px] text-warn">{{ t('uc.self.quotaFull') }}</span>
    </div>
    <slot :full="full" />
  </div>
</template>
