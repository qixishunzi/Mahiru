<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NButton, NForm, NFormItem, NInput, NInputNumber, NSelect, NSpin, NStep, NSteps } from 'naive-ui'
import { ArchiveRestore, Database, HardDrive, ImageUp, Link2 } from '@lucide/vue'
import { publicApi } from '@/api'
import { isApiError } from '@/api/client'
import type { SetupInput } from '@/api/types'
import { systemApi } from '@/api/system'
import { useSystemStore } from '@/stores/system'
import { useAuthStore } from '@/stores/auth'
import { useUiStore } from '@/stores/ui'
import { LOCALES, i18n, type Locale } from '@/i18n'
import { feedback, reportError } from '@/services/feedback'
import { errorMessage } from '@/utils/labels'
import { meetsPasswordPolicy, passwordScore } from '@/utils/password'
import AuthShell from '@/components/common/AuthShell.vue'
import { BACKUP_GROUPS, BACKUP_GROUP_NAMES, BACKUP_MONO_KEYS, BACKUP_SECRET_KEYS, type BackupGroup } from '@/components/system/backupTargets'
import type { RemoteBackupFile } from '@/api/system'
import { formatBytes, formatDateTime } from '@/utils/format'
import { iconUrl } from '@/components/common/BrandMark.vue'

// 初始化向导: 数据库 → 管理员 → 面板. Only the setup link's token opens it
// (internal/panel/firstrun.go); the new administrator is signed in at the end.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const system = useSystemStore()
const auth = useAuthStore()
const ui = useUiStore()

const token = String(route.query.token ?? '')
// '' checking · 'ok' · 'missing' · 'bad' · 'error'
const tokenState = ref<'' | 'ok' | 'missing' | 'bad' | 'error'>(token ? '' : 'missing')
const checkError = ref('')
const step = ref(1)
const errors = ref<Record<string, string>>({})
const serverError = ref('')
const busy = ref(false)
const restarting = ref(false)

type Driver = 'sqlite' | 'postgres'
const db = ref({ driver: 'sqlite' as Driver, host: '127.0.0.1', port: 5432, user: 'mahiru', password: '', name: 'mahiru', sslmode: 'disable' })
const currentDriver = ref<Driver>('sqlite')

const form = ref({
  site_name: system.info?.name || 'Mahiru',
  // the address this page was opened with (IP:port or domain)
  public_url: window.location.origin,
  agent_url: window.location.origin,
  locale: String(i18n.global.locale.value),
  admin_username: '',
  admin_email: '',
  admin_password: '',
  confirm: '',
})

async function check(): Promise<{ database: Driver; public_url: string } | null> {
  try {
    return await publicApi.post<{ database: Driver; public_url: string }>('/setup/check', { token })
  } catch (e) {
    if (isApiError(e) && e.status === 403) {
      tokenState.value = 'bad'
    } else {
      tokenState.value = 'error'
      checkError.value = errorMessage(e)
    }
    return null
  }
}

async function runCheck() {
  if (!token) return
  tokenState.value = ''
  checkError.value = ''
  const r = await check()
  if (!r) return
  tokenState.value = 'ok'
  currentDriver.value = r.database
  db.value.driver = r.database
}

onMounted(() => {
  void runCheck()
})

// ---- step 1: database ----
const sslOptions = ['disable', 'require', 'verify-full'].map((v) => ({ label: v, value: v }))
let pollTimer: ReturnType<typeof setTimeout> | undefined
onBeforeUnmount(() => clearTimeout(pollTimer))

function waitForRestart(driver: Driver): Promise<boolean> {
  const deadline = Date.now() + 90_000
  return new Promise((resolve) => {
    const tick = async () => {
      if (Date.now() > deadline) return resolve(false)
      try {
        const r = await publicApi.post<{ database: Driver }>('/setup/check', { token })
        if (r.database === driver) return resolve(true)
      } catch {
        // still restarting
      }
      pollTimer = setTimeout(tick, 1000)
    }
    pollTimer = setTimeout(tick, 1500)
  })
}

async function saveDatabase() {
  if (busy.value) return
  const e: Record<string, string> = {}
  const d = db.value
  if (d.driver === 'postgres') {
    if (!d.host.trim()) e.host = t('setup.required')
    if (!d.user.trim()) e.user = t('setup.required')
    if (!d.name.trim()) e.name = t('setup.required')
  }
  errors.value = e
  if (Object.keys(e).length) return
  if (d.driver === 'sqlite' && currentDriver.value === 'sqlite') {
    step.value = 2
    return
  }
  serverError.value = ''
  busy.value = true
  try {
    const r = await publicApi.post<{ restart: boolean }>('/setup/database', { token, ...d, port: d.port || 5432 })
    if (r.restart) {
      restarting.value = true
      const ok = await waitForRestart(d.driver)
      restarting.value = false
      if (!ok) {
        serverError.value = t('setup.dbRestartFailed')
        return
      }
      currentDriver.value = d.driver
    }
    step.value = 2
  } catch (err) {
    serverError.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

// ---- step 2: administrator ----
const score = computed(() => passwordScore(form.value.admin_password))
function validateAdmin(): boolean {
  const e: Record<string, string> = {}
  const u = form.value.admin_username.trim()
  if (u.length < 3 || u.length > 64) e.admin_username = t('setup.usernameLength')
  if (!meetsPasswordPolicy(form.value.admin_password)) e.admin_password = t('auth.passwordWeak')
  if (form.value.confirm !== form.value.admin_password) e.confirm = t('auth.passwordMismatch')
  errors.value = e
  return !Object.keys(e).length
}

// ---- step 3: panel ----
const iconFile = ref<File | null>(null)
const iconPreview = ref('')
const iconInput = ref<HTMLInputElement | null>(null)
function pickIcon(ev: Event) {
  const el = ev.target as HTMLInputElement
  const f = el.files?.[0]
  el.value = ''
  if (!f) return
  if (f.size > 1 << 20) {
    feedback.error(t('sett.iconTooLarge'))
    return
  }
  if (iconPreview.value) URL.revokeObjectURL(iconPreview.value)
  iconFile.value = f
  iconLinkOpen.value = false
  iconLink.value = ''
  iconPreview.value = URL.createObjectURL(f)
}
function clearIcon() {
  if (iconPreview.value) URL.revokeObjectURL(iconPreview.value)
  iconFile.value = null
  iconPreview.value = ''
}
// 图片链接 (image host): the panel downloads it after setup
const iconLinkOpen = ref(false)
const iconLink = ref('')
function toggleIconLink() {
  iconLinkOpen.value = !iconLinkOpen.value
  if (iconLinkOpen.value) clearIcon()
  else iconLink.value = ''
}

const isUrl = (s: string) => {
  if (!s) return true
  try {
    const u = new URL(s)
    return (u.protocol === 'http:' || u.protocol === 'https:') && !!u.host
  } catch {
    return false
  }
}

async function finish() {
  if (busy.value) return
  const e: Record<string, string> = {}
  if (!form.value.public_url || !isUrl(form.value.public_url)) e.public_url = t('setup.invalidUrl')
  if (!isUrl(form.value.agent_url)) e.agent_url = t('setup.invalidUrl')
  if (iconLink.value.trim() && !isUrl(iconLink.value.trim())) e.icon_url = t('setup.invalidUrl')
  errors.value = e
  if (Object.keys(e).length) return
  serverError.value = ''
  busy.value = true
  const username = form.value.admin_username.trim()
  try {
    const body: SetupInput = {
      token,
      site_name: form.value.site_name.trim(),
      public_url: form.value.public_url.trim().replace(/\/+$/, ''),
      agent_url: form.value.agent_url.trim().replace(/\/+$/, ''),
      locale: form.value.locale,
      admin_username: username,
      admin_email: form.value.admin_email.trim(),
      admin_password: form.value.admin_password,
    }
    await publicApi.post('/setup', body)
  } catch (err) {
    if (isApiError(err) && err.details.length) {
      errors.value = err.fieldErrors()
      if ((err.details[0]?.field ?? '').startsWith('admin_')) step.value = 2
    }
    serverError.value = errorMessage(err)
    busy.value = false
    return
  }
  system.markInitialized()
  if (form.value.locale === 'zh-CN' || form.value.locale === 'en') {
    await ui.changeLocale(form.value.locale as Locale).catch(() => undefined)
  }
  try {
    await auth.login({ username, password: form.value.admin_password })
    if (iconFile.value) await systemApi.uploadIcon(iconFile.value)
    else if (iconLink.value.trim()) await systemApi.iconFromUrl(iconLink.value.trim())
  } catch (err) {
    reportError(err)
  }
  await system.load(true).catch(() => null)
  busy.value = false
  feedback.success(t('setup.done'))
  await router.replace(auth.me ? '/admin' : { name: 'admin-login' })
}

// ---- 从备份恢复 ----
const restoreMode = ref(false)
const restoreFile = ref<File | null>(null)
const restorePass = ref('')
// 'file' · 'cloud'
const restoreSource = ref<'file' | 'cloud'>('file')
const cloudTarget = ref<BackupGroup>('s3')
const cloudConfig = ref<Record<BackupGroup, Record<string, string>>>(
  Object.fromEntries(BACKUP_GROUP_NAMES.map((g) => [g, Object.fromEntries(BACKUP_GROUPS[g].keys.map((k) => [k, '']))])) as Record<
    BackupGroup,
    Record<string, string>
  >,
)
const cloudFiles = ref<RemoteBackupFile[] | null>(null)
const cloudPick = ref('')
const cloudTargetOptions = BACKUP_GROUP_NAMES.map((g) => ({ label: BACKUP_GROUPS[g].title, value: g }))
const cloudReady = computed(() => BACKUP_GROUPS[cloudTarget.value].required.every((k) => !!cloudConfig.value[cloudTarget.value][k]?.trim()))
const cloudSource = () => ({
  target: cloudTarget.value,
  config: Object.fromEntries(Object.entries(cloudConfig.value[cloudTarget.value]).map(([k, v]) => [k, BACKUP_SECRET_KEYS.has(k) ? v : v.trim()])),
})

async function listCloud() {
  if (busy.value) return
  serverError.value = ''
  cloudFiles.value = null
  cloudPick.value = ''
  busy.value = true
  try {
    cloudFiles.value = await publicApi.post<RemoteBackupFile[]>('/setup/remote/list', { token, source: cloudSource() })
    cloudPick.value = cloudFiles.value[0]?.name ?? ''
  } catch (err) {
    serverError.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

function pickRestore(e: Event) {
  const input = e.target as HTMLInputElement
  restoreFile.value = input.files?.[0] ?? null
  serverError.value = ''
}

async function waitRestored(): Promise<boolean> {
  const deadline = Date.now() + 120_000
  await new Promise((r) => setTimeout(r, 2500))
  while (Date.now() < deadline) {
    try {
      const res = await fetch('/api/v1/system/info', { cache: 'no-store' })
      if (res.ok && (await res.json())?.data?.initialized) return true
    } catch {
      // still restarting
    }
    await new Promise((r) => setTimeout(r, 1500))
  }
  return false
}

async function restoreBackup() {
  if (busy.value) return
  if (restoreSource.value === 'file' ? !restoreFile.value : !cloudPick.value) return
  serverError.value = ''
  busy.value = true
  try {
    if (restoreSource.value === 'cloud') {
      await publicApi.post('/setup/remote/restore', { token, source: cloudSource(), name: cloudPick.value, passphrase: restorePass.value })
    } else if (restoreFile.value) {
      const fd = new FormData()
      fd.append('token', token)
      fd.append('passphrase', restorePass.value)
      fd.append('file', restoreFile.value)
      await publicApi.post('/setup/restore', fd)
    }
    restarting.value = true
    const ok = await waitRestored()
    restarting.value = false
    if (!ok) {
      serverError.value = t('setup.dbRestartFailed')
      return
    }
    system.markInitialized()
    await system.load(true).catch(() => null)
    feedback.success(t('setup.restored'))
    await router.replace({ name: 'admin-login' })
  } catch (err) {
    serverError.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

function next() {
  if (busy.value) return
  serverError.value = ''
  if (step.value === 1) void saveDatabase()
  else if (step.value === 2 && validateAdmin()) step.value = 3
  else if (step.value === 3) void finish()
}

const localeOptions = LOCALES.map((l) => ({ label: l.label, value: l.value }))
const fieldStatus = (k: string) => (errors.value[k] ? 'error' : undefined)
</script>

<template>
  <AuthShell :title="t('setup.welcome')" wide>
    <div v-if="tokenState === ''" class="flex justify-center py-10"><NSpin /></div>
    <div v-else-if="tokenState === 'error'" class="flex flex-col gap-3">
      <NAlert type="error" :show-icon="false">{{ checkError || t('state.errorTitle') }}</NAlert>
      <div>
        <NButton secondary @click="runCheck">{{ t('common.retry') }}</NButton>
      </div>
    </div>
    <NAlert v-else-if="tokenState !== 'ok'" type="warning" :show-icon="false">
      {{ tokenState === 'missing' ? t('setup.noToken') : t('setup.badToken') }}
    </NAlert>

    <div v-else-if="restoreMode" class="flex flex-col gap-4">
      <div class="grid grid-cols-2 gap-3">
        <button
          v-for="opt in [
            { v: 'file' as const, label: t('setup.restoreFromFile') },
            { v: 'cloud' as const, label: t('setup.restoreFromCloud') },
          ]"
          :key="opt.v"
          type="button"
          class="rounded-xl border px-4 py-2.5 text-center font-medium transition-colors"
          :class="restoreSource === opt.v ? 'border-brand bg-brand-softer' : 'border-line hover:bg-surface-2'"
          :disabled="busy"
          @click="(restoreSource = opt.v), (serverError = '')"
        >
          {{ opt.label }}
        </button>
      </div>
      <template v-if="restoreSource === 'cloud'">
        <NSelect v-model:value="cloudTarget" :options="cloudTargetOptions" :disabled="busy" @update:value="cloudFiles = null" />
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <NInput
            v-for="k in BACKUP_GROUPS[cloudTarget].keys"
            :key="`${cloudTarget}.${k}`"
            v-model:value="cloudConfig[cloudTarget][k]"
            :type="BACKUP_SECRET_KEYS.has(k) ? 'password' : 'text'"
            :show-password-on="BACKUP_SECRET_KEYS.has(k) ? 'click' : undefined"
            :class="BACKUP_MONO_KEYS.has(k) ? 'mono' : ''"
            :placeholder="t(`bak.${cloudTarget}.${k}`) + (BACKUP_GROUPS[cloudTarget].required.includes(k) ? ' *' : '')"
            :disabled="busy"
            :input-props="{ autocomplete: 'off' }"
          />
        </div>
        <NButton secondary :loading="busy && !restarting && cloudFiles === null" :disabled="!cloudReady || busy" @click="listCloud">
          {{ t('setup.listBackups') }}
        </NButton>
        <div v-if="cloudFiles && !cloudFiles.length" class="text-center text-[13px] text-ink-3">{{ t('bak.noCloudBackups') }}</div>
        <div v-else-if="cloudFiles" class="flex max-h-56 flex-col divide-y divide-line overflow-y-auto rounded-xl border border-line">
          <button
            v-for="f in cloudFiles"
            :key="f.name"
            type="button"
            class="flex items-center justify-between gap-3 px-3 py-2 text-left transition-colors"
            :class="cloudPick === f.name ? 'bg-brand-softer' : 'hover:bg-surface-2'"
            :disabled="busy"
            @click="cloudPick = f.name"
          >
            <span class="mono min-w-0 truncate text-[12.5px]">{{ f.name }}</span>
            <span class="flex-none text-[12px] text-ink-3">{{ formatDateTime(f.modified) }}<template v-if="f.size"> · {{ formatBytes(f.size) }}</template></span>
          </button>
        </div>
      </template>
      <label
        v-else
        class="flex cursor-pointer items-center gap-3 rounded-xl border border-dashed px-4 py-4 transition-colors"
        :class="restoreFile ? 'border-brand bg-brand-softer' : 'border-line hover:bg-surface-2'"
      >
        <ArchiveRestore :size="20" :class="restoreFile ? 'text-brand' : 'text-ink-3'" />
        <span class="min-w-0 truncate">{{ restoreFile ? restoreFile.name : t('setup.restoreFile') }}</span>
        <input type="file" class="hidden" :disabled="busy" @change="pickRestore" />
      </label>
      <NInput
        v-model:value="restorePass"
        type="password"
        show-password-on="click"
        :placeholder="t('setup.restorePass')"
        :disabled="busy"
        :input-props="{ autocomplete: 'off' }"
      />
      <div v-if="restarting" class="flex items-center gap-2 text-[13px] text-ink-3"><NSpin :size="14" />{{ t('setup.dbRestarting') }}</div>
      <NAlert v-if="serverError" type="error" :show-icon="false">{{ serverError }}</NAlert>
      <div class="flex items-center justify-between gap-2">
        <NButton :disabled="busy" @click="(restoreMode = false), (serverError = '')">{{ t('common.prev') }}</NButton>
        <NButton
          type="primary"
          :loading="busy && (restarting || cloudFiles !== null || restoreSource === 'file')"
          :disabled="restoreSource === 'file' ? !restoreFile : !cloudPick"
          @click="restoreBackup"
        >
          {{ t('setup.restoreRun') }}
        </NButton>
      </div>
    </div>

    <template v-else>
      <NSteps :current="step" size="small" class="mb-6">
        <NStep :title="t('setup.stepDatabase')" />
        <NStep :title="t('setup.stepAdmin')" />
        <NStep :title="t('setup.stepSite')" />
      </NSteps>

      <NForm label-placement="top" :disabled="busy" @submit.prevent="next">
        <template v-if="step === 1">
          <div class="mb-5 grid grid-cols-2 gap-3">
            <button
              v-for="opt in [
                { v: 'sqlite' as const, label: t('setup.dbSqlite'), icon: HardDrive },
                { v: 'postgres' as const, label: t('setup.dbPostgres'), icon: Database },
              ]"
              :key="opt.v"
              type="button"
              class="flex items-center gap-3 rounded-xl border px-4 py-3.5 text-left transition-colors"
              :class="db.driver === opt.v ? 'border-brand bg-brand-softer' : 'border-line hover:bg-surface-2'"
              @click="db.driver = opt.v"
            >
              <component :is="opt.icon" :size="20" :class="db.driver === opt.v ? 'text-brand' : 'text-ink-3'" />
              <span class="font-medium">{{ opt.label }}</span>
            </button>
          </div>
          <div v-if="db.driver === 'postgres'" class="grid grid-cols-[1fr_120px] gap-x-3">
            <NFormItem :label="t('setup.dbHost')" required :validation-status="fieldStatus('host')" :feedback="errors.host">
              <NInput v-model:value="db.host" />
            </NFormItem>
            <NFormItem :label="t('setup.dbPort')">
              <NInputNumber v-model:value="db.port" :min="1" :max="65535" />
            </NFormItem>
            <NFormItem :label="t('setup.dbUser')" required :validation-status="fieldStatus('user')" :feedback="errors.user">
              <NInput v-model:value="db.user" :input-props="{ autocomplete: 'off' }" />
            </NFormItem>
            <NFormItem :label="t('setup.dbSslmode')">
              <NSelect v-model:value="db.sslmode" :options="sslOptions" />
            </NFormItem>
            <NFormItem :label="t('setup.dbPassword')">
              <NInput v-model:value="db.password" type="password" show-password-on="click" :input-props="{ autocomplete: 'new-password' }" />
            </NFormItem>
            <NFormItem :label="t('setup.dbName')" required :validation-status="fieldStatus('name')" :feedback="errors.name">
              <NInput v-model:value="db.name" />
            </NFormItem>
          </div>
          <div v-if="restarting" class="mb-4 flex items-center gap-2 text-[13px] text-ink-3">
            <NSpin :size="14" />{{ t('setup.dbRestarting') }}
          </div>
        </template>

        <template v-else-if="step === 2">
          <NFormItem
            :label="t('setup.adminUsername')"
            required
            :validation-status="fieldStatus('admin_username')"
            :feedback="errors.admin_username"
          >
            <NInput v-model:value="form.admin_username" :input-props="{ autocomplete: 'username' }" />
          </NFormItem>
          <NFormItem :label="t('setup.adminEmail')" :validation-status="fieldStatus('admin_email')" :feedback="errors.admin_email">
            <NInput v-model:value="form.admin_email" :input-props="{ autocomplete: 'email', type: 'email' }" />
          </NFormItem>
          <NFormItem required :validation-status="fieldStatus('admin_password')" :feedback="errors.admin_password">
            <template #label><FieldLabel :text="t('setup.adminPassword')" :help="t('auth.passwordPolicy')" /></template>
            <div class="flex w-full flex-col gap-2">
              <NInput
                v-model:value="form.admin_password"
                type="password"
                show-password-on="click"
                :input-props="{ autocomplete: 'new-password' }"
              />
              <div class="grid grid-cols-4 gap-1" aria-hidden="true">
                <span
                  v-for="i in 4"
                  :key="i"
                  class="h-1 rounded-full"
                  :class="i <= score ? (score >= 3 ? 'bg-ok' : 'bg-warn') : 'bg-surface-3'"
                />
              </div>
            </div>
          </NFormItem>
          <NFormItem :label="t('auth.passwordConfirm')" required :validation-status="fieldStatus('confirm')" :feedback="errors.confirm">
            <NInput v-model:value="form.confirm" type="password" :input-props="{ autocomplete: 'new-password' }" />
          </NFormItem>
        </template>

        <template v-else>
          <NFormItem :label="t('setup.siteIcon')">
            <div class="flex items-center gap-3">
              <img
                :src="iconPreview || iconUrl(0)"
                alt=""
                class="h-12 w-12 flex-none rounded-lg bg-white object-cover ring-1 ring-black/5"
              />
              <NButton size="small" @click="iconInput?.click()">
                <template #icon><ImageUp :size="14" /></template>
                {{ t('setup.iconPick') }}
              </NButton>
              <NButton size="small" :type="iconLinkOpen ? 'primary' : 'default'" secondary @click="toggleIconLink">
                <template #icon><Link2 :size="14" /></template>
                {{ t('setup.iconLink') }}
              </NButton>
              <NButton v-if="iconFile" size="small" quaternary @click="clearIcon">{{ t('setup.iconDefault') }}</NButton>
              <input ref="iconInput" type="file" accept="image/png,image/jpeg,image/gif,image/webp" class="hidden" @change="pickIcon" />
            </div>
          </NFormItem>
          <NFormItem v-if="iconLinkOpen" :show-label="false" :validation-status="fieldStatus('icon_url')" :feedback="errors.icon_url">
            <NInput v-model:value="iconLink" placeholder="https://" />
          </NFormItem>
          <NFormItem :label="t('setup.siteName')">
            <NInput v-model:value="form.site_name" />
          </NFormItem>
          <NFormItem required :validation-status="fieldStatus('public_url')" :feedback="errors.public_url">
            <template #label><FieldLabel :text="t('setup.publicUrl')" :help="t('setup.publicUrlHint')" /></template>
            <NInput v-model:value="form.public_url" placeholder="https://panel.example.com" />
          </NFormItem>
          <NFormItem :validation-status="fieldStatus('agent_url')" :feedback="errors.agent_url">
            <template #label><FieldLabel :text="t('setup.agentUrl')" :help="t('setup.agentUrlHint')" /></template>
            <NInput v-model:value="form.agent_url" placeholder="https://panel.example.com" />
          </NFormItem>
          <NFormItem :label="t('setup.locale')">
            <NSelect v-model:value="form.locale" :options="localeOptions" />
          </NFormItem>
        </template>

        <NAlert v-if="serverError" type="error" :show-icon="false" class="mb-4">{{ serverError }}</NAlert>

        <div class="flex items-center justify-between gap-2">
          <NButton v-if="step > 1" :disabled="busy" @click="(step--, (serverError = ''))">{{ t('common.prev') }}</NButton>
          <NButton v-else-if="currentDriver === 'sqlite'" quaternary :disabled="busy" @click="(restoreMode = true), (serverError = '')">
            <template #icon><ArchiveRestore :size="16" /></template>
            {{ t('setup.restore') }}
          </NButton>
          <span v-else />
          <NButton type="primary" attr-type="submit" :loading="busy">
            {{ step < 3 ? t('common.next') : t('setup.submit') }}
          </NButton>
        </div>
      </NForm>
    </template>
  </AuthShell>
</template>
