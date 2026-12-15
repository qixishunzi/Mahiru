<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NTag } from 'naive-ui'
import { Download, ExternalLink, RefreshCw, RotateCw } from '@lucide/vue'
import { panelUpdateApi, type PanelUpdateInfo } from '@/api/ops'
import { useAuthStore } from '@/stores/auth'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { formatDateTime } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'

// 在线更新: the panel's version against the latest GitHub release, and a
// one-click update that runs `mahiru update` on the server (database backup,
// verified download, restart, rollback when the new version does not start),
// with its log here.
const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('updates:write'))

const info = ref<PanelUpdateInfo | null>(null)
const loading = ref(false)
const starting = ref(false)
const following = ref(false)
const startedFrom = ref('')
let timer: ReturnType<typeof setTimeout> | null = null

async function load(refresh = false) {
  loading.value = true
  try {
    info.value = await panelUpdateApi.get(refresh)
  } catch (e) {
    if (!following.value) reportError(e)
  } finally {
    loading.value = false
  }
}
onMounted(async () => {
  await load()
  const s = info.value?.updater.status
  if (s === 'queued' || s === 'running' || info.value?.updater.pending) follow()
})
onBeforeUnmount(() => {
  if (timer) clearTimeout(timer)
})

const updater = computed(() => info.value?.updater)
const running = computed(() => !!updater.value && (updater.value.pending || updater.value.status === 'queued' || updater.value.status === 'running'))

const reinstalling = ref(false)
// a newer release, or the current one installed again
async function start() {
  const v = info.value?.latest?.version
  const again = !info.value?.available
  const content = again
    ? t('pupd.confirmReinstall', { version: info.value?.current ?? '' })
    : t('pupd.confirm', { from: info.value?.current ?? '', to: v })
  if (!v || !(await confirmDialog({ content }))) return
  starting.value = true
  try {
    const st = again ? await panelUpdateApi.reinstall() : await panelUpdateApi.update(v)
    // the queued request, without the previous run's log and result
    if (info.value) info.value = { ...info.value, updater: st }
    reinstalling.value = again
    startedFrom.value = info.value?.current ?? ''
    follow()
  } catch (e) {
    reportError(e)
  } finally {
    starting.value = false
  }
}

// the panel restarts during the update: requests fail for a while, then the
// new version answers
function follow() {
  following.value = true
  const tick = async () => {
    try {
      info.value = await panelUpdateApi.get(false)
    } catch {
      // restarting
    }
    const s = info.value?.updater.status
    if (s === 'ok' || s === 'failed') {
      following.value = false
      if (s === 'ok') {
        feedback.success(t('pupd.done', { version: info.value?.current ?? '' }))
      }
      return
    }
    timer = setTimeout(tick, 2000)
  }
  timer = setTimeout(tick, 1500)
}
function reloadPage() {
  window.location.reload()
}
// release notes are GitHub Markdown: shown as plain lines with the markup
// dropped and the links clickable
const notes = computed(() =>
  (info.value?.latest?.notes ?? '')
    .split(/\r?\n/)
    .map((raw) => {
      const heading = /^#{1,6}\s/.test(raw)
      const text = raw
        .replace(/^#{1,6}\s+/, '')
        .replace(/^\s*[-*]\s+/, '· ')
        .replace(/\*\*|__|`/g, '')
        .replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g, '$1 $2')
      const parts = text.split(/(https?:\/\/\S+)/).filter(Boolean)
      return { heading, parts: parts.map((p) => (/^https?:\/\//.test(p) ? { text: p, href: p } : { text: p, href: '' })) }
    }),
)
const updated = computed(
  () => updater.value?.status === 'ok' && !!startedFrom.value && (reinstalling.value || info.value?.current !== startedFrom.value),
)
</script>

<template>
  <div class="flex flex-col gap-3">
    <PageHeader :title="t('pupd.title')" />

    <section class="m-panel p-5">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <dl class="m-kv m-0">
          <dt>{{ t('pupd.current') }}</dt>
          <dd class="mono font-semibold">{{ info?.current ?? '—' }}</dd>
          <dt>{{ t('pupd.latest') }}</dt>
          <dd class="flex flex-wrap items-center gap-2">
            <template v-if="info?.latest">
              <span class="mono font-semibold">{{ info.latest.version }}</span>
              <NTag v-if="info.available" size="small" type="warning" :bordered="false">{{ t('pupd.available') }}</NTag>
              <NTag v-else size="small" type="success" :bordered="false">{{ t('pupd.upToDate') }}</NTag>
              <span class="inline-flex items-center gap-2 whitespace-nowrap">
                <span class="text-[12px] text-ink-3">{{ formatDateTime(info.latest.published_at) }}</span>
                <a v-if="info.latest.url" :href="info.latest.url" target="_blank" rel="noopener noreferrer" class="m-link inline-flex items-center gap-1 text-[12.5px]">
                  {{ t('pupd.notes') }}<ExternalLink :size="12" />
                </a>
              </span>
            </template>
            <span v-else class="text-[12.5px] text-ink-3">{{ info?.check_error ? t('pupd.checkFailed', { error: info.check_error }) : '—' }}</span>
          </dd>
        </dl>
        <div class="flex gap-2">
          <NButton :loading="loading" @click="load(true)">
            <template #icon><RefreshCw :size="14" /></template>
            {{ t('pupd.check') }}
          </NButton>
          <NButton
            v-if="canWrite && info?.latest"
            :type="info.available ? 'primary' : 'default'"
            :loading="starting"
            :disabled="running || !updater?.installed"
            @click="start"
          >
            <template #icon>
              <Download v-if="info.available" :size="14" />
              <RotateCw v-else :size="14" />
            </template>
            {{ info.available ? t('pupd.update', { version: info.latest.version }) : t('pupd.reinstall') }}
          </NButton>
        </div>
      </div>
      <NAlert v-if="info && !updater?.installed" type="info" :show-icon="false" class="mt-4 text-[12.5px]">
        {{ t('pupd.noUpdater') }}
        <code class="mono">mahiru update</code>
      </NAlert>
    </section>

    <section v-if="running || updater?.log" class="m-panel p-5">
      <div class="mb-2 flex items-center justify-between gap-2">
        <h3 class="m-0 text-[14px] font-semibold">{{ t('pupd.log') }}</h3>
        <span
          class="text-[12.5px]"
          :class="updater?.status === 'ok' ? 'text-ok' : updater?.status === 'failed' ? 'text-bad' : 'text-ink-3'"
          >{{ t(`pupd.status.${running ? 'running' : updater?.status || 'running'}`) }}</span
        >
      </div>
      <CodeBlock :code="updater?.log || t('pupd.waiting')" max-height="360px" wrap />
      <div v-if="updated" class="mt-3 flex items-center justify-between gap-2 text-[12.5px]">
        <span class="text-ok">{{ t('pupd.done', { version: info?.current ?? '' }) }}</span>
        <NButton size="small" type="primary" @click="reloadPage">
          <template #icon><RefreshCw :size="14" /></template>
          {{ t('pupd.reload') }}
        </NButton>
      </div>
    </section>

    <section v-if="info?.latest?.notes" class="m-panel p-5">
      <h3 class="m-0 mb-2 text-[14px] font-semibold">{{ t('pupd.notesTitle', { version: info.latest.version }) }}</h3>
      <div class="max-h-[320px] overflow-auto text-[13px] leading-relaxed text-ink-2">
        <p v-for="(line, i) in notes" :key="i" class="m-0 min-h-[1em] break-words" :class="line.heading ? 'mt-2 font-semibold text-ink' : ''">
          <template v-for="(seg, j) in line.parts" :key="j">
            <a v-if="seg.href" :href="seg.href" target="_blank" rel="noopener noreferrer" class="m-link break-all">{{ seg.text }}</a>
            <span v-else>{{ seg.text }}</span>
          </template>
        </p>
      </div>
    </section>
  </div>
</template>
