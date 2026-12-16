<script setup lang="ts">
import { computed, ref, watch, type FunctionalComponent, type VNodeChild } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCollapse, NCollapseItem, NForm, NFormItem } from 'naive-ui'
import FieldLabel from '@/components/common/FieldLabel.vue'
import type { MetaField, ResourceMeta, ResourceRow } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { isApiError } from '@/api/client'
import { fieldLabel, resourceLabel } from '@/utils/labels'
import { tOr } from '@/i18n'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { useRefStore } from '@/stores/refs'
import FieldInput from './FieldInput.vue'
import { FormShell } from './formShells'
import { renderValue } from './renderValue'
import type { FormFieldContext, FormMode, FormModel, ResourceOverrides } from './types'

const props = defineProps<{
  show: boolean
  resource: string
  meta: ResourceMeta
  mode: FormMode
  row: ResourceRow | null
  defaults?: FormModel
  overrides?: ResourceOverrides
  title?: string
  /** Renders the form in place (e.g. a settings tab) instead of in a drawer. */
  inline?: boolean
  /** Disables all fields and hides the Save action (used for read-only row viewing). */
  readonly?: boolean
}>()
const emit = defineEmits<{ 'update:show': [boolean]; saved: [ResourceRow] }>()
const { t } = useI18n()
const { isMobile } = useBreakpoint()
const refs = useRefStore()

// Stable wrapper for render callbacks. An inline arrow passed to `:is` is a new
// component type on every render, which remounts the subtree (custom inputs
// lose focus and state on each keystroke).
const RenderFn: FunctionalComponent<{ render: () => VNodeChild }> = (p) => p.render()
RenderFn.props = ['render']

const model = ref<FormModel>({})
const initial = ref('')
const errors = ref<Record<string, string>>({})
const invalidJson = ref<Set<string>>(new Set())
const saving = ref(false)

const clone = <T,>(v: T): T => (v === undefined ? v : (JSON.parse(JSON.stringify(v)) as T))

function emptyFor(f: MetaField): unknown {
  if (f.default !== undefined) return clone(f.default)
  switch (f.type) {
    case 'bool':
      return false
    case 'int':
    case 'float':
    case 'bytes':
    case 'bps':
      return 0
    case 'refs':
    case 'tags':
    case 'cidrs':
      return []
    case 'ref':
    case 'datetime':
    case 'json':
      return null
    default:
      return ''
  }
}

const visibleFields = computed(() =>
  props.meta.fields.filter((f) => {
    const o = props.overrides?.form?.[f.name]
    if (f.hidden && !o) return false
    if (props.mode === 'create' && f.read_only) return false
    if (o?.hidden === true) return false
    return true
  }),
)

function ctxFor(f: MetaField): FormFieldContext {
  return { model: model.value, field: f, mode: props.mode, row: props.row }
}

/** Field feedback: the error, else the help / immutability note, plus a warning for unenforced settings. */
/** Under a field only errors show; explanations sit behind the "?" next to the label. */
function feedbackFor(f: MetaField): string | undefined {
  return errors.value[f.name] || undefined
}
function helpFor(f: MetaField): string | undefined {
  const base = props.overrides?.form?.[f.name]?.help ?? (props.mode === 'edit' && f.immutable ? t('resource.fieldImmutable') : undefined)
  if (!f.not_enforced) return base
  return base ? `${base} · ${t('resource.notEnforced')}` : t('resource.notEnforced')
}

function isHidden(f: MetaField): boolean {
  const h = props.overrides?.form?.[f.name]?.hidden
  return typeof h === 'function' ? h(ctxFor(f)) : false
}

const groups = computed(() => {
  const out: { key: string; fields: MetaField[] }[] = []
  for (const f of visibleFields.value) {
    const key = f.group ?? ''
    let g = out.find((x) => x.key === key)
    if (!g) {
      g = { key, fields: [] }
      out.push(g)
    }
    g.fields.push(f)
  }
  // a page may order its form fields (so related short fields pair up); the rest keep the meta order
  const order = props.overrides?.formOrder
  if (order?.length) {
    const rank = (n: string) => {
      const i = order.indexOf(n)
      return i < 0 ? order.length : i
    }
    for (const g of out) g.fields = [...g.fields].sort((a, b) => rank(a.name) - rank(b.name))
  }
  // the folded "advanced" settings come last
  return [...out.filter((g) => g.key !== 'advanced'), ...out.filter((g) => g.key === 'advanced')]
})
const advancedOpen = ref(false)

// long or multi-line inputs (and custom editors) take the whole row; short ones share it
const WIDE_TYPES = new Set(['text', 'code', 'json', 'tags', 'cidrs', 'refs', 'secret'])
function isWide(f: MetaField): boolean {
  const o = props.overrides?.form?.[f.name]
  if (o?.half) return false
  return WIDE_TYPES.has(f.type) || !!o?.render
}

/**
 * Fields that take a whole row: wide ones, and a short one that would otherwise
 * sit alone (an odd one out before a wide field or at the end), so the grid has
 * no empty half-rows.
 */
const fullRow = computed(() => {
  const out = new Set<string>()
  for (const g of groups.value) {
    let run: MetaField[] = []
    const close = () => {
      if (run.length % 2 === 1) out.add(run[run.length - 1]!.name)
      run = []
    }
    for (const f of g.fields) {
      if (isHidden(f)) continue
      if (isWide(f)) {
        close()
        out.add(f.name)
      } else run.push(f)
    }
    close()
  }
  return out
})

function reset() {
  errors.value = {}
  invalidJson.value = new Set()
  const m: FormModel = {}
  if (props.mode === 'create') {
    for (const f of props.meta.fields) if (!f.read_only) m[f.name] = emptyFor(f)
    Object.assign(m, props.overrides?.defaults?.() ?? {}, clone(props.defaults ?? {}))
  } else if (props.row) {
    for (const f of props.meta.fields) {
      const v = props.row[f.name]
      m[f.name] = f.type === 'secret' ? '' : clone(v === undefined ? emptyFor(f) : v)
    }
  }
  model.value = m
  initial.value = JSON.stringify(m)
}

watch(
  () => props.show,
  (s) => {
    if (s && !props.inline) reset()
  },
  { immediate: true },
)
// in place, the form follows the row it edits
watch(
  () => (props.inline ? JSON.stringify(props.row ?? null) : ''),
  () => {
    if (props.inline) reset()
  },
  { immediate: true },
)

const dirty = computed(() => JSON.stringify(model.value) !== initial.value)

async function close() {
  if (saving.value) return
  if (props.inline) {
    reset()
    return
  }
  if (!props.readonly && dirty.value) {
    const ok = await confirmDialog({ content: t('resource.unsavedChanges') })
    if (!ok) return
  }
  emit('update:show', false)
}

function isEmpty(v: unknown): boolean {
  return v === null || v === undefined || v === '' || (Array.isArray(v) && v.length === 0)
}

function buildPayload(): FormModel {
  const out: FormModel = {}
  for (const f of props.meta.fields) {
    const o = props.overrides?.form?.[f.name]
    if (f.read_only || (f.hidden && !o)) continue
    if (o?.hidden === true && props.mode === 'edit') continue
    const v = model.value[f.name]
    if (f.type === 'secret') {
      if (typeof v === 'string' && v !== '' && v !== '******') out[f.name] = v
      continue
    }
    if (props.mode === 'create') {
      if (v !== undefined) out[f.name] = v
    } else {
      if (f.immutable) continue
      const before = props.row?.[f.name]
      if (JSON.stringify(v ?? null) !== JSON.stringify(before ?? null)) out[f.name] = v
    }
  }
  // extra (non-meta) keys written by overrides.formExtra
  const known = new Set(props.meta.fields.map((f) => f.name))
  for (const [k, v] of Object.entries(model.value)) {
    if (known.has(k)) continue
    if (props.mode === 'create' || JSON.stringify(v ?? null) !== JSON.stringify(props.row?.[k] ?? null)) out[k] = v
  }
  return props.overrides?.transform ? props.overrides.transform(out, props.mode, props.row) : out
}

function validateLocal(): boolean {
  const errs: Record<string, string> = {}
  for (const f of visibleFields.value) {
    if (isHidden(f)) continue
    if (f.required && !f.read_only && f.type !== 'bool' && f.type !== 'secret' && isEmpty(model.value[f.name])) {
      errs[f.name] = t('common.required')
    }
    if (f.required && f.type === 'secret' && props.mode === 'create' && isEmpty(model.value[f.name])) {
      errs[f.name] = t('common.required')
    }
    if (invalidJson.value.has(f.name)) errs[f.name] = t('common.jsonInvalid', { msg: '' })
  }
  errors.value = errs
  return Object.keys(errs).length === 0
}

async function submit() {
  if (props.readonly || saving.value) return
  if (!validateLocal()) return
  const payload = buildPayload()
  if (props.mode === 'edit' && Object.keys(payload).length === 0) {
    feedback.info(t('resource.noChanges'))
    if (!props.inline) emit('update:show', false)
    return
  }
  saving.value = true
  try {
    const saved =
      props.mode === 'create'
        ? await resourceApi.create(props.resource, payload)
        : await resourceApi.update(props.resource, props.row!.id, payload)
    if (saved && typeof saved === 'object' && 'id' in saved) refs.seed(props.resource, [saved])
    feedback.success(props.mode === 'create' ? t('resource.created') : t('resource.updated'))
    initial.value = JSON.stringify(model.value)
    emit('saved', saved)
    if (!props.inline) emit('update:show', false)
  } catch (e) {
    if (isApiError(e) && e.details.length) errors.value = e.fieldErrors()
    reportError(e)
  } finally {
    saving.value = false
  }
}

function onValid(name: string, ok: boolean) {
  const s = new Set(invalidJson.value)
  if (ok) s.delete(name)
  else s.add(name)
  invalidJson.value = s
}

const heading = computed(
  () =>
    props.title ??
    (props.mode === 'create'
      ? t('resource.createTitle', { name: resourceLabel(props.resource) })
      : props.readonly
        ? t('resource.detailTitle', { name: resourceLabel(props.resource) })
        : t('resource.editTitle', { name: resourceLabel(props.resource) })),
)
const width = computed(() => (isMobile.value ? '100%' : (props.overrides?.drawerWidth ?? 560)))
const groupLabel = (key: string) => (key ? tOr(`fieldGroups.${key}`, fieldLabel(key)) : '')
/** A section with one visible field labelled like the section ("有效期") shows the label once. */
function titleRepeatsField(g: { key: string; fields: MetaField[] }): boolean {
  const shown = g.fields.filter((f) => !isHidden(f))
  return shown.length === 1 && (props.overrides?.form?.[shown[0]!.name]?.label ?? fieldLabel(shown[0]!.name)) === groupLabel(g.key)
}
</script>

<template>
  <FormShell
    :inline="!!inline"
    :show="show"
    :width="width"
    :dirty="dirty && !readonly"
    :heading="heading"
    @open="emit('update:show', true)"
    @close="close"
  >
    <template #default>
      <div v-if="!visibleFields.length" class="py-8 text-center text-ink-3">{{ t('resource.noFields') }}</div>
      <NForm :disabled="readonly" label-placement="top" require-mark-placement="right-hanging" @submit.prevent="submit">
        <template v-for="g in groups" :key="g.key">
          <section v-if="g.fields.some((f) => !isHidden(f))" class="mb-2">
          <!-- rarely used settings ("advanced" group) stay folded until opened or one of them has an error -->
          <NCollapse
            v-if="g.key === 'advanced'"
            :expanded-names="advancedOpen || g.fields.some((f) => errors[f.name]) ? ['adv'] : []"
            class="mt-2"
            @update:expanded-names="(n: unknown) => (advancedOpen = Array.isArray(n) && n.includes('adv'))"
          >
            <NCollapseItem :title="t('resource.advanced')" name="adv">
              <div class="m-form-grid">
                <template v-for="f in g.fields" :key="f.name">
                  <NFormItem
                    v-if="!isHidden(f)"
                    :class="{ 'm-form-wide': fullRow.has(f.name) }"
                    :required="!!f.required && !f.read_only"
                    :validation-status="errors[f.name] ? 'error' : undefined"
                    :feedback="feedbackFor(f)"
                  >
                    <template #label
                      ><FieldLabel :text="overrides?.form?.[f.name]?.label ?? fieldLabel(f.name)" :help="helpFor(f)"
                    /></template>
                    <div v-if="f.read_only" class="min-h-[34px] py-1.5 text-[13px]">
                      <RenderFn :render="() => renderValue(f, row?.[f.name])" />
                    </div>
                    <RenderFn v-else-if="overrides?.form?.[f.name]?.render" :render="() => overrides!.form![f.name]!.render!(ctxFor(f))" />
                    <FieldInput
                      v-else
                      v-model="model[f.name]"
                      :field="f"
                      :mode="mode"
                      :original="row?.[f.name]"
                      :disabled="readonly || (mode === 'edit' && !!f.immutable)"
                      :options="overrides?.form?.[f.name]?.options"
                      :ref-filters="overrides?.form?.[f.name]?.refFilters?.(model)"
                      @valid="(ok: boolean) => onValid(f.name, ok)"
                    />
                  </NFormItem>
                </template>
              </div>
            </NCollapseItem>
          </NCollapse>
          <div v-else-if="g.key && !titleRepeatsField(g)" class="m-eyebrow mb-1.5 mt-2">{{ groupLabel(g.key) }}</div>
          <div class="m-form-grid">
            <template v-for="f in g.key === 'advanced' ? [] : g.fields" :key="f.name">
              <NFormItem
                v-if="!isHidden(f)"
                :class="{ 'm-form-wide': fullRow.has(f.name) }"
                :required="!!f.required && !f.read_only"
                :validation-status="errors[f.name] ? 'error' : undefined"
                :feedback="feedbackFor(f)"
              >
                <template #label><FieldLabel :text="overrides?.form?.[f.name]?.label ?? fieldLabel(f.name)" :help="helpFor(f)" /></template>
                <div v-if="f.read_only" class="min-h-[34px] py-1.5 text-[13px]">
                  <RenderFn :render="() => renderValue(f, row?.[f.name])" />
                </div>
                <RenderFn v-else-if="overrides?.form?.[f.name]?.render" :render="() => overrides!.form![f.name]!.render!(ctxFor(f))" />
                <FieldInput
                  v-else
                  v-model="model[f.name]"
                  :field="f"
                  :mode="mode"
                  :original="row?.[f.name]"
                  :disabled="readonly || (mode === 'edit' && !!f.immutable)"
                  :options="overrides?.form?.[f.name]?.options"
                  :ref-filters="overrides?.form?.[f.name]?.refFilters?.(model)"
                  @valid="(ok: boolean) => onValid(f.name, ok)"
                />
              </NFormItem>
            </template>
          </div>
          </section>
        </template>
        <RenderFn v-if="overrides?.formExtra" :render="() => overrides!.formExtra!({ model, mode, row })" />
        <button type="submit" hidden />
      </NForm>
    </template>
    <template #footer>
      <div class="flex w-full items-center justify-end gap-2">
        <NButton :disabled="saving || (inline && !dirty)" @click="close">
          {{ readonly ? t('common.close') : inline ? t('common.reset') : t('common.cancel') }}
        </NButton>
        <NButton v-if="!readonly" type="primary" :loading="saving" :disabled="inline && !dirty" @click="submit">{{ t('common.save') }}</NButton>
      </div>
    </template>
  </FormShell>
</template>
