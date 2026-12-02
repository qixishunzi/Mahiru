<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NTag } from 'naive-ui'
import { Cloud } from '@lucide/vue'
import { warpApi, type WarpStatus } from '@/api/routing'
import { useAuthStore } from '@/stores/auth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'

// Cloudflare WARP for one server: install (a free account and the WireGuard
// outbound "warp"), an optional WARP+ key, uninstall.
const props = defineProps<{ serverId: string; status: WarpStatus | null }>()
const emit = defineEmits<{ changed: [WarpStatus] }>()
const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('outbounds:write'))

const busy = ref<'install' | 'license' | 'remove' | null>(null)
const license = ref('')

async function install() {
  busy.value = 'install'
  try {
    emit('changed', await warpApi.install(props.serverId))
    feedback.success(t('warp.installedOk'))
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = null
  }
}
async function upgrade() {
  if (!license.value.trim()) return
  busy.value = 'license'
  try {
    emit('changed', await warpApi.license(props.serverId, license.value.trim()))
    license.value = ''
    feedback.success(t('warp.plusOk'))
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = null
  }
}
async function uninstall() {
  if (!(await confirmDialog({ content: t('warp.uninstallConfirm'), danger: true }))) return
  busy.value = 'remove'
  try {
    await warpApi.uninstall(props.serverId)
    emit('changed', { installed: false, plus: false })
    feedback.success(t('warp.removed'))
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = null
  }
}
</script>

<template>
  <section class="m-panel px-4 py-3">
    <div class="flex flex-wrap items-center gap-2">
      <Cloud :size="16" class="text-[#f38020]" />
      <span class="text-[14px] font-semibold">{{ t('warp.title') }}</span>
      <template v-if="status?.installed">
        <NTag size="small" :bordered="false" type="success">{{ t('warp.installed') }}</NTag>
        <NTag size="small" :bordered="false">{{ status.plus ? t('warp.plus') : t('warp.free') }}</NTag>
      </template>
      <span class="ml-auto flex gap-1.5">
        <NButton v-if="canWrite && status && !status.installed" size="small" type="primary" :loading="busy === 'install'" @click="install">
          {{ t('warp.install') }}
        </NButton>
        <NButton v-if="canWrite && status?.installed" size="small" secondary type="error" :loading="busy === 'remove'" @click="uninstall">
          {{ t('warp.uninstall') }}
        </NButton>
      </span>
    </div>
    <p v-if="!status?.installed" class="m-0 mt-1.5 text-[12.5px] text-ink-3">
      {{ t('warp.terms') }}
      <a href="https://www.cloudflare.com/application/terms/" target="_blank" rel="noopener noreferrer" class="text-brand">{{
        t('warp.termsLink')
      }}</a>
    </p>
    <div v-if="canWrite && status?.installed && !status.plus" class="mt-2.5 flex flex-wrap items-center gap-2">
      <NInput v-model:value="license" size="small" :placeholder="t('warp.licensePlaceholder')" class="max-w-[320px]" />
      <NButton size="small" secondary :disabled="!license.trim()" :loading="busy === 'license'" @click="upgrade">{{ t('warp.upgrade') }}</NButton>
    </div>
  </section>
</template>
