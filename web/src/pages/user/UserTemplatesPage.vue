<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NSelect, NTag } from 'naive-ui'
import { Copy, Eye, Pencil, Plus, Trash2 } from '@lucide/vue'
import { BLANK_TEMPLATES, ucTemplateApi, type FileFormat, type UserTemplate } from '@/api/templates'
import { useAsync } from '@/composables/useAsync'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import AppDialog from '@/components/common/AppDialog.vue'
import TimeText from '@/components/common/TimeText.vue'
import TemplateCodeEditor from '@/components/templates/TemplateCodeEditor.vue'
import TemplateSourcePicker from '@/components/templates/TemplateSourcePicker.vue'

// 订阅模板 (user center): the templates on offer, read-only, and the user's
// own, which they upload, write and preview with their own nodes.
const { t } = useI18n()
const state = useAsync((s) => ucTemplateApi.list(s))
const formats = computed(() => state.data.value?.formats ?? [])
const formatName = (f: string) => formats.value.find((x) => x.format === f)?.name ?? f
const offered = computed(() => (state.data.value?.templates ?? []).filter((x) => !x.mine))
const own = computed(() => (state.data.value?.templates ?? []).filter((x) => x.mine))
const maxOwn = computed(() => state.data.value?.max_own ?? 10)

// ---- editor dialog: new, edit (own) or view (offered) ----
const show = ref(false)
const mode = ref<'new' | 'edit' | 'view'>('new')
const step = ref<'pick' | 'edit'>('pick')
const editId = ref('')
const draft = ref({ name: '', format: 'clash' as FileFormat, content: '' })
const saving = ref(false)
const openingId = ref<string | null>(null)
const deletingIds = reactive<Record<string, boolean>>({})

function openNew() {
  mode.value = 'new'
  step.value = 'pick'
  editId.value = ''
  draft.value = { name: '', format: 'clash', content: '' }
  show.value = true
}
async function openTemplate(x: UserTemplate, m: 'edit' | 'view') {
  if (openingId.value) return
  openingId.value = x.id
  try {
    const full = await ucTemplateApi.get(x.id)
    mode.value = m
    step.value = 'edit'
    editId.value = x.id
    draft.value = { name: full.name, format: full.format, content: full.content ?? '' }
    show.value = true
  } catch (e) {
    reportError(e)
  } finally {
    openingId.value = null
  }
}
function copyAsMine() {
  mode.value = 'new'
  step.value = 'edit'
  editId.value = ''
  draft.value = { ...draft.value, name: t('uc.tpl.copyName', { name: draft.value.name }) }
}
function onFormat(f: FileFormat) {
  const wasBlank = Object.values(BLANK_TEMPLATES).includes(draft.value.content)
  draft.value.format = f
  if (wasBlank) draft.value.content = BLANK_TEMPLATES[f]
}
function onDetected(d: { format?: FileFormat; name?: string }) {
  if (d.format) draft.value.format = d.format
  if (d.name && !draft.value.name) draft.value.name = d.name
}

const canSave = computed(() => mode.value !== 'view' && !!draft.value.name.trim() && !!draft.value.content.trim())
async function save() {
  if (!canSave.value || saving.value) return
  saving.value = true
  const input = { name: draft.value.name.trim(), format: draft.value.format, content: draft.value.content }
  try {
    if (mode.value === 'edit') await ucTemplateApi.update(editId.value, input)
    else {
      const created = await ucTemplateApi.create(input)
      mode.value = 'edit'
      step.value = 'edit'
      editId.value = created.id
    }
    feedback.success(t('uc.tpl.saved'))
    await state.run()
  } catch (e) {
    reportError(e)
  } finally {
    saving.value = false
  }
}
async function remove(x: UserTemplate) {
  if (deletingIds[x.id]) return
  if (!(await confirmDialog({ content: t('uc.tpl.deleteConfirm', { name: x.name }), danger: true }))) return
  deletingIds[x.id] = true
  try {
    await ucTemplateApi.remove(x.id)
    feedback.success(t('uc.tpl.deleted'))
    await state.run()
  } catch (e) {
    reportError(e)
  } finally {
    delete deletingIds[x.id]
  }
}
const dialogTitle = computed(() =>
  mode.value === 'new' ? t('uc.tpl.create') : mode.value === 'view' ? draft.value.name : t('uc.tpl.edit') + ' · ' + draft.value.name,
)
</script>

<template>
  <div>
    <PageHeader :title="t('uc.tpl.title')">
      <NButton type="primary" :disabled="own.length >= maxOwn" @click="openNew">
        <template #icon><Plus :size="15" /></template>
        {{ t('uc.tpl.create') }}
      </NButton>
    </PageHeader>
    <AsyncState :loading="state.loading.value && !state.data.value" :error="state.error.value" path="/api/v1/user/templates" @retry="state.run">
      <div class="flex flex-col gap-4">
        <section class="m-panel overflow-hidden">
          <header class="flex items-center justify-between border-b border-line px-4 py-3">
            <h2 class="m-0 text-[14.5px] font-semibold text-ink">{{ t('uc.tpl.own') }}</h2>
            <span class="num text-[12px] text-ink-3">{{ t('uc.tpl.limit', { n: own.length, max: maxOwn }) }}</span>
          </header>
          <ul v-if="own.length" class="m-0 list-none divide-y divide-line p-0">
            <li v-for="x in own" :key="x.id" class="flex items-center gap-3 px-4 py-2.5">
              <div class="min-w-0 flex-1">
                <div class="truncate text-[13.5px] text-ink">{{ x.name }}</div>
                <div class="flex items-center gap-2 text-[12px] text-ink-3">
                  <NTag size="tiny" :bordered="false">{{ formatName(x.format) }}</NTag>
                  <TimeText :value="x.updated_at" />
                </div>
              </div>
              <NButton
                size="small"
                secondary
                :loading="openingId === x.id"
                :disabled="!!openingId || !!deletingIds[x.id]"
                @click="openTemplate(x, 'edit')"
              >
                <template #icon><Pencil :size="13" /></template>
                {{ t('uc.tpl.edit') }}
              </NButton>
              <NButton
                size="small"
                quaternary
                type="error"
                :loading="!!deletingIds[x.id]"
                :disabled="!!deletingIds[x.id] || openingId === x.id"
                :aria-label="t('uc.tpl.delete')"
                @click="remove(x)"
              >
                <template #icon><Trash2 :size="14" /></template>
              </NButton>
            </li>
          </ul>
          <div v-else class="px-4 py-6 text-center text-[12.5px] text-ink-3">{{ t('uc.tpl.none') }}</div>
        </section>

        <section class="m-panel overflow-hidden">
          <header class="border-b border-line px-4 py-3">
            <h2 class="m-0 text-[14.5px] font-semibold text-ink">{{ t('uc.tpl.available') }}</h2>
          </header>
          <ul v-if="offered.length" class="m-0 list-none divide-y divide-line p-0">
            <li v-for="x in offered" :key="x.id" class="flex items-center gap-3 px-4 py-2.5">
              <div class="min-w-0 flex-1">
                <div class="truncate text-[13.5px] text-ink">{{ x.name }}</div>
                <div class="flex min-w-0 items-center gap-2 text-[12px] text-ink-3">
                  <NTag size="tiny" :bordered="false" class="flex-none">{{ formatName(x.format) }}</NTag>
                  <span v-if="x.remark" class="min-w-0 truncate">{{ x.remark }}</span>
                </div>
              </div>
              <NButton
                size="small"
                secondary
                :loading="openingId === x.id"
                :disabled="!!openingId"
                @click="openTemplate(x, 'view')"
              >
                <template #icon><Eye :size="13" /></template>
                {{ t('uc.tpl.view') }}
              </NButton>
            </li>
          </ul>
          <div v-else class="px-4 py-6 text-center text-[12.5px] text-ink-3">{{ t('uc.tpl.none') }}</div>
        </section>
      </div>
    </AsyncState>

    <AppDialog v-model:show="show" :title="dialogTitle" width="1180px" :mask-closable="false">
      <div class="flex flex-col gap-3">
        <div v-if="mode !== 'view'" class="grid grid-cols-1 gap-3 sm:grid-cols-[1fr_200px]">
          <NInput v-model:value="draft.name" :placeholder="t('ftpl.name')" maxlength="64" />
          <NSelect
            :value="draft.format"
            :disabled="mode === 'edit'"
            :options="formats.map((f) => ({ label: f.name, value: f.format }))"
            @update:value="onFormat"
          />
        </div>
        <TemplateSourcePicker
          v-if="mode === 'new' && step === 'pick'"
          v-model:content="draft.content"
          :format="draft.format"
          @detected="onDetected"
          @ready="step = 'edit'"
        />
        <TemplateCodeEditor
          v-else
          v-model:content="draft.content"
          :format="draft.format"
          :formats="formats"
          :preview="(i) => ucTemplateApi.preview(i)"
          :readonly="mode === 'view'"
        />
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <NButton v-if="mode === 'view'" :disabled="own.length >= maxOwn" @click="copyAsMine">
            <template #icon><Copy :size="14" /></template>
            {{ t('uc.tpl.copy') }}
          </NButton>
          <NButton v-if="mode === 'new' && step === 'pick'" secondary :disabled="!draft.content.trim()" @click="step = 'edit'">
            {{ t('common.next') }}
          </NButton>
          <NButton @click="show = false">{{ t('common.close') }}</NButton>
          <NButton v-if="mode !== 'view'" type="primary" :disabled="!canSave" :loading="saving" @click="save">{{ t('common.save') }}</NButton>
        </div>
      </template>
    </AppDialog>
  </div>
</template>
