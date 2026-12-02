<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NFormItem, NInput, NSelect, NSwitch } from 'naive-ui'
import { RefreshCw } from '@lucide/vue'
import type { SiteSettings } from '@/api/types'
import { systemApi, type ClientIpInfo } from '@/api/system'
import FieldLabel from '@/components/common/FieldLabel.vue'

// 真实 IP: where the visitor's address comes from behind proxies and CDNs
// (internal/realip), with what the panel sees for the current request.
const form = defineModel<SiteSettings>({ required: true })
const { t } = useI18n()

const MODES = ['', 'direct', 'proxy', 'cloudflare', 'edgeone', 'esa', 'header'] as const
const modeOptions = computed(() => MODES.map((m) => ({ label: t(`sett.realIp.modes.${m || 'auto'}`), value: m })))
const mode = computed({
  get: () => form.value.real_ip_mode ?? '',
  set: (v: string) => (form.value.real_ip_mode = v),
})
// CDNs whose server ranges are not built in
const needsRanges = computed(() => ['proxy', 'edgeone', 'esa', 'header'].includes(mode.value))
const trustedText = computed({
  get: () => (form.value.real_ip_trusted ?? []).join('\n'),
  set: (v: string) =>
    (form.value.real_ip_trusted = v
      .split(/[\s,]+/)
      .map((x) => x.trim())
      .filter(Boolean)),
})

const seen = ref<ClientIpInfo | null>(null)
const checking = ref(false)
async function check() {
  checking.value = true
  try {
    seen.value = await systemApi.clientIp()
  } catch {
    seen.value = null
  } finally {
    checking.value = false
  }
}
onMounted(check)
const suggestion = computed(() => {
  const d = seen.value?.detected
  return d && d !== mode.value && !(d === 'cloudflare' && mode.value === '') ? d : ''
})
</script>

<template>
  <section class="m-panel p-5">
    <h3 class="m-0 mb-4 text-[14px] font-semibold">{{ t('sett.realIp.title') }}</h3>
    <NFormItem>
      <template #label><FieldLabel :text="t('sett.realIp.mode')" :help="t('sett.realIp.modeHelp')" /></template>
      <NSelect v-model:value="mode" :options="modeOptions" />
    </NFormItem>
    <NFormItem v-if="mode === 'header'" :label="t('sett.realIp.header')">
      <NInput v-model:value="form.real_ip_header" class="mono" placeholder="X-Client-IP" />
    </NFormItem>
    <NFormItem v-if="needsRanges && !form.real_ip_trust_all">
      <template #label><FieldLabel :text="t('sett.realIp.trusted')" :help="t('sett.realIp.trustedHelp')" /></template>
      <NInput v-model:value="trustedText" type="textarea" class="mono" :autosize="{ minRows: 2, maxRows: 6 }" placeholder="43.152.0.0/16" />
    </NFormItem>
    <NFormItem v-if="mode !== 'direct' && mode !== ''" :show-feedback="false" class="mb-3">
      <template #label><FieldLabel :text="t('sett.realIp.trustAll')" :help="t('sett.realIp.trustAllHelp')" /></template>
      <NSwitch v-model:value="form.real_ip_trust_all" />
    </NFormItem>
    <div class="flex flex-wrap items-center gap-2 rounded-md bg-surface-2 px-3 py-2 text-[12.5px]">
      <span class="text-ink-3">{{ t('sett.realIp.seen') }}</span>
      <span class="mono font-semibold text-ink">{{ seen?.ip || '—' }}</span>
      <span v-if="seen && seen.peer !== seen.ip" class="text-ink-3">{{ t('sett.realIp.via', { peer: seen.peer }) }}</span>
      <span v-if="suggestion" class="text-warn">{{ t('sett.realIp.suggest', { mode: t(`sett.realIp.modes.${suggestion}`) }) }}</span>
      <NButton size="tiny" quaternary class="ml-auto" :loading="checking" :aria-label="t('sett.realIp.recheck')" @click="check">
        <template #icon><RefreshCw :size="13" /></template>
      </NButton>
    </div>
  </section>
</template>
