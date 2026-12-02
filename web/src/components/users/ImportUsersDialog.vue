<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NInput, NModal } from 'naive-ui'
import { usersApi, type ImportUserResult } from '@/api/users'
import { feedback, reportError } from '@/services/feedback'
import { readFileText } from '@/utils/browser'
import { parseUserImport } from './importUsers'

// POST /users/import — JSON array or CSV (username,email,password,plan_id,remark).
const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; imported: [] }>()
const { t } = useI18n()

const text = ref('')
const results = ref<ImportUserResult[] | null>(null)
const running = ref(false)
const fileInput = ref<HTMLInputElement | null>(null)

watch(
  () => props.show,
  (s) => {
    if (s) {
      text.value = ''
      results.value = null
    }
  },
)

const parsed = computed(() => parseUserImport(text.value))
const okCount = computed(() => (results.value ?? []).filter((r) => !r.error).length)
const failed = computed(() => (results.value ?? []).filter((r) => r.error))

async function pickFile(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  try {
    text.value = await readFileText(f)
  } catch (err) {
    reportError(err)
  }
  if (fileInput.value) fileInput.value.value = ''
}

async function submit() {
  if (!parsed.value.rows.length) return
  running.value = true
  try {
    results.value = await usersApi.importUsers(parsed.value.rows)
    feedback.success(t('usr.import.done', { ok: okCount.value, fail: failed.value.length }))
    emit('imported')
  } catch (e) {
    reportError(e)
  } finally {
    running.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('usr.import.title')"
    style="width: min(640px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <p class="m-0 mb-2 text-[12.5px] text-ink-2">{{ t('usr.import.hint') }}</p>
    <pre class="m-code m-0 mb-3 text-[12px]">username,email,password,plan_id,remark</pre>
    <NInput
      v-model:value="text"
      type="textarea"
      class="mono"
      :autosize="{ minRows: 8, maxRows: 18 }"
      :input-props="{ spellcheck: false }"
      :disabled="running"
    />
    <div class="mt-2 flex flex-wrap items-center justify-between gap-2 text-[12px]">
      <span v-if="text.trim()" :class="parsed.error ? 'text-bad' : 'text-ink-3'">
        <template v-if="parsed.error">{{ t(`usr.import.error.${parsed.error}`) }}</template>
        <template v-else>{{ t('usr.import.parsed', { n: parsed.rows.length, skipped: parsed.skipped.length }) }}</template>
      </span>
      <span v-else />
      <label class="m-link cursor-pointer">
        {{ t('usr.import.file') }}
        <input ref="fileInput" type="file" accept=".csv,.json,.txt,text/csv,application/json" class="hidden" @change="pickFile" />
      </label>
    </div>

    <NAlert v-if="results" :type="failed.length ? 'warning' : 'success'" :show-icon="false" class="mt-3">
      <div class="text-[13px]">{{ t('usr.import.done', { ok: okCount, fail: failed.length }) }}</div>
      <ul v-if="failed.length" class="m-0 mt-2 max-h-40 list-none overflow-auto p-0 text-[12px]">
        <li v-for="r in failed" :key="r.username">
          <span class="font-medium">{{ r.username }}</span> <span class="text-ink-3">{{ r.error }}</span>
        </li>
      </ul>
    </NAlert>

    <div class="mt-4 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ results ? t('common.close') : t('common.cancel') }}</NButton>
      <NButton type="primary" :loading="running" :disabled="!parsed.rows.length || !!results" @click="submit">
        {{ t('common.import') }}
      </NButton>
    </div>
  </NModal>
</template>
