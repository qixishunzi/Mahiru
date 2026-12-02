<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRoute } from 'vue-router'
import { NAlert, NButton, NInput, NSelect, NSwitch, NTabPane, NTabs, NTag } from 'naive-ui'
import { Play, Save } from '@lucide/vue'
import type { ProxyGroupSpec, ResourceMeta, ResourceRow, SubscriptionTemplate } from '@/api/types'
import { resourceApi } from '@/api/resources'
import { billingApi } from '@/api/billing'
import { useAuthStore } from '@/stores/auth'
import { useMetaStore } from '@/stores/meta'
import { useRefStore } from '@/stores/refs'
import { useAsync } from '@/composables/useAsync'
import { useQueryParam } from '@/composables/useQueryParam'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import { isApiError } from '@/api/client'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import JsonEditor from '@/components/common/JsonEditor.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import ClientSelect from '@/components/billing/ClientSelect.vue'
import ProxyGroupEditor from '@/components/billing/ProxyGroupEditor.vue'
import RulesEditor from '@/components/billing/RulesEditor.vue'
import { normalizeGroups, validateGroups } from '@/components/billing/groups'
import { validateRules } from '@/components/billing/rules'
import { templatePatch, templateScopeResource } from '@/components/billing/templateScope'
import AdminFileTemplateEditor from '@/components/templates/AdminFileTemplateEditor.vue'

interface Draft {
  name: string
  client: string
  scope: string
  scope_id: string | null
  parent_id: string | null
  groups: ProxyGroupSpec[]
  rules: string[]
  rule_sets: string[]
  dns: Record<string, unknown> | null
  override: string
  content: string
  is_default: boolean
  remark: string
}

const { t } = useI18n()
const route = useRoute()
const auth = useAuthStore()
const metaStore = useMetaStore()
const refStore = useRefStore()

const id = computed(() => String(route.params.id ?? ''))
const canWrite = computed(() => auth.can('sub_templates:write'))
const section = useQueryParam('section', 'groups')

const tpl = useAsync((signal) => resourceApi.get<SubscriptionTemplate>('subscription-templates', id.value, signal))
const meta = shallowRef<ResourceMeta | null>(null)
const declared = computed(() => (meta.value ? new Set(meta.value.fields.map((f) => f.name)) : null))
const scopeEnum = computed(() => meta.value?.fields.find((f) => f.name === 'scope')?.enum ?? ['global', 'client', 'plan', 'user'])

function toDraft(x: SubscriptionTemplate): Draft {
  return {
    name: x.name ?? '',
    client: x.client || 'any',
    scope: x.scope || 'global',
    scope_id: x.scope_id ?? null,
    parent_id: x.parent_id ?? null,
    groups: normalizeGroups(x.groups),
    rules: [...(x.rules ?? [])],
    rule_sets: [...(x.rule_sets ?? [])],
    dns: x.dns ?? null,
    override: x.override ?? '',
    content: x.content ?? '',
    is_default: !!x.is_default,
    remark: x.remark ?? '',
  }
}

const draft = ref<Draft | null>(null)
const original = ref<Draft | null>(null)
const dnsValid = ref(true)

watch(
  () => tpl.data.value,
  (x) => {
    if (!x) return
    draft.value = toDraft(x)
    original.value = toDraft(x)
  },
  { immediate: true },
)

onMounted(async () => {
  meta.value = await metaStore.get('subscription-templates').catch(() => null)
})

const patch = computed(() =>
  draft.value && original.value
    ? templatePatch(draft.value as unknown as Record<string, unknown>, original.value as unknown as Record<string, unknown>, declared.value)
    : {},
)
const dirty = computed(() => Object.keys(patch.value).length > 0)

const groupIssues = computed(() => (draft.value ? validateGroups(draft.value.groups) : []))
const ruleIssues = computed(() =>
  draft.value ? validateRules(draft.value.rules, new Set(draft.value.groups.map((g) => g.name))) : [],
)
const blocking = computed(
  () => groupIssues.value.some((x) => x.level === 'error') || ruleIssues.value.some((x) => x.level === 'error') || !dnsValid.value,
)

const saving = ref(false)
async function save() {
  if (!draft.value || !dirty.value || saving.value || !canWrite.value) return
  if (blocking.value) {
    feedback.error(t('errors.validation_failed'))
    return
  }
  saving.value = true
  try {
    const saved = await resourceApi.update<SubscriptionTemplate>('subscription-templates', id.value, patch.value)
    tpl.data.value = saved
    refStore.seed('subscription-templates', [saved as unknown as ResourceRow])
    feedback.success(t('tpl.saved'))
  } catch (e) {
    if (isApiError(e) && e.details.length) reportError(e, t('errors.validation_failed'))
    else reportError(e)
  } finally {
    saving.value = false
  }
}

function onKey(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
    e.preventDefault()
    void save()
  }
}
function onBeforeUnload(e: BeforeUnloadEvent) {
  if (dirty.value) e.preventDefault()
}
onMounted(() => {
  window.addEventListener('keydown', onKey)
  window.addEventListener('beforeunload', onBeforeUnload)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('beforeunload', onBeforeUnload)
})
onBeforeRouteLeave(async (to, from) => {
  // query-only changes (switching sections) stay on the page
  if (to.path === from.path) return true
  if (!dirty.value) return true
  return confirmDialog({ content: t('tpl.leaveConfirm') })
})

function onGroups(v: { groups: ProxyGroupSpec[]; rules: string[] }) {
  if (!draft.value) return
  draft.value = { ...draft.value, groups: v.groups, rules: v.rules }
}

const groupNames = computed(() => draft.value?.groups.map((g) => g.name).filter(Boolean) ?? [])
const ruleSetNames = computed(() => (draft.value?.rule_sets ?? []).map((rid) => refStore.label('rule-sets', rid)))

// --- render test ----------------------------------------------------------------
const renderFormat = ref<string | null>(null)
const renderUser = ref<string | null>(null)
const rendered = ref<string | null>(null)
const renderInfo = shallowRef<{ filtered: { node: string; reason: string }[]; warnings: string[] }>({ filtered: [], warnings: [] })
const renderError = shallowRef<unknown>(null)
const rendering = ref(false)

async function render() {
  if (!renderFormat.value) return
  rendering.value = true
  renderError.value = null
  try {
    const r = await billingApi.renderTemplate(id.value, { format: renderFormat.value, user_id: renderUser.value || undefined })
    rendered.value = r.body
    renderInfo.value = { filtered: r.filtered ?? [], warnings: r.warnings ?? [] }
  } catch (e) {
    rendered.value = null
    renderError.value = e
  } finally {
    rendering.value = false
  }
}

const scopeResource = computed(() => templateScopeResource(draft.value?.scope))
const scopeOptions = computed(() => scopeEnum.value.map((v) => ({ label: enumLabel(v), value: v })))
const sectionIssueCount = computed(() => ({
  groups: groupIssues.value.length,
  rules: ruleIssues.value.length,
}))
const pageTitle = computed(() => draft.value?.name || tpl.data.value?.name || t('tpl.editTitle'))
</script>

<template>
  <div>
    <AsyncState
      v-if="!draft"
      :loading="tpl.loading.value"
      :error="tpl.error.value"
      :path="`/api/v1/admin/subscription-templates/${id}`"
      @retry="tpl.run"
    />
    <AdminFileTemplateEditor
      v-else-if="tpl.data.value?.kind === 'file'"
      :template="tpl.data.value"
      @saved="(x: SubscriptionTemplate) => (tpl.data.value = x)"
    />
    <template v-else>
      <PageHeader :title="pageTitle" :back="{ name: 'subscription-templates' }">
        <template #badge>
          <NTag size="small" :bordered="false">{{ draft.client }}</NTag>
          <span v-if="tpl.data.value" class="num text-[12px] text-ink-3">v{{ tpl.data.value.version }}</span>
          <NTag v-if="dirty" size="small" type="warning" :bordered="false">{{ t('tpl.unsaved') }}</NTag>
        </template>
        <template #meta>
          <div v-if="tpl.data.value" class="mt-1 text-[12px] text-ink-3">
            {{ t('fields.updated_at') }} · <TimeText :value="tpl.data.value.updated_at" />
          </div>
        </template>
        <NButton v-if="canWrite" type="primary" :loading="saving" :disabled="!dirty" :title="t('tpl.saveShortcut')" @click="save">
          <template #icon><Save :size="15" /></template>
          {{ t('common.save') }}
        </NButton>
      </PageHeader>

      <NTabs v-model:value="section" type="line" animated>
        <NTabPane name="basic" :tab="t('tpl.sections.basic')">
          <div class="m-panel grid max-w-3xl grid-cols-1 gap-x-5 gap-y-4 p-5 md:grid-cols-2">
            <div class="flex flex-col gap-1 md:col-span-2">
              <span class="text-[13px]">{{ t('fields.name') }}</span>
              <NInput v-model:value="draft.name" :disabled="!canWrite" />
            </div>
            <div class="flex flex-col gap-1">
              <span class="text-[13px]">{{ t('fields.client') }}</span>
              <ClientSelect v-model="draft.client" allow-any :disabled="!canWrite" />
            </div>
            <div class="flex flex-col gap-1">
              <span class="text-[13px]">{{ t('fields.scope') }}</span>
              <NSelect
                :value="draft.scope"
                :options="scopeOptions"
                :disabled="!canWrite"
                @update:value="
                  (v: string) => {
                    if (draft) draft = { ...draft, scope: v, scope_id: null }
                  }
                "
              />
            </div>
            <div v-if="scopeResource" class="flex flex-col gap-1">
              <span class="text-[13px]">{{ t('fields.scope_id') }}</span>
              <RefSelect :key="scopeResource" v-model="draft.scope_id" :resource="scopeResource" :disabled="!canWrite" />
            </div>
            <div class="flex flex-col gap-1">
              <span class="text-[13px]">{{ t('fields.parent_id') }}</span>
              <RefSelect v-model="draft.parent_id" resource="subscription-templates" :exclude="[id]" :disabled="!canWrite" />
            </div>
            <div class="flex items-center gap-2 md:col-span-2">
              <NSwitch v-model:value="draft.is_default" :disabled="!canWrite" />
              <span class="text-[13px]">{{ t('fields.is_default') }}</span>
            </div>
            <div class="flex flex-col gap-1 md:col-span-2">
              <span class="text-[13px]">{{ t('fields.remark') }}</span>
              <NInput v-model:value="draft.remark" type="textarea" :rows="2" :disabled="!canWrite" />
            </div>
          </div>
        </NTabPane>

        <NTabPane name="groups">
          <template #tab>
            {{ t('tpl.sections.groups') }}
            <span v-if="sectionIssueCount.groups" class="num ml-1.5 rounded bg-bad-soft px-1.5 text-[11px] text-bad">{{ sectionIssueCount.groups }}</span>
          </template>
          <ProxyGroupEditor :groups="draft.groups" :rules="draft.rules" :disabled="!canWrite" @update="onGroups" />
        </NTabPane>

        <NTabPane name="rules">
          <template #tab>
            {{ t('tpl.sections.rules') }}
            <span v-if="sectionIssueCount.rules" class="num ml-1.5 rounded bg-warn-soft px-1.5 text-[11px] text-warn">{{ sectionIssueCount.rules }}</span>
          </template>
          <RulesEditor v-model="draft.rules" :targets="groupNames" :rule-set-names="ruleSetNames" :disabled="!canWrite" />
        </NTabPane>

        <NTabPane name="ruleSets" :tab="`${t('tpl.sections.ruleSets')} · ${t('tpl.sections.dns')}`">
          <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
            <section class="m-panel p-4">
              <h3 class="m-0 mb-1 text-[14px] font-semibold">{{ t('tpl.sections.ruleSets') }}</h3>
              <RefSelect v-model="draft.rule_sets" resource="rule-sets" multiple :disabled="!canWrite" />
            </section>
            <section class="m-panel p-4">
              <h3 class="m-0 mb-1 text-[14px] font-semibold">{{ t('tpl.sections.dns') }}</h3>
              <JsonEditor
                :model-value="draft.dns"
                expect="object"
                :rows="14"
                :readonly="!canWrite"
                @update:model-value="(v: unknown) => draft && (draft.dns = (v as Record<string, unknown> | null) ?? null)"
                @valid="(ok: boolean) => (dnsValid = ok)"
              />
            </section>
          </div>
        </NTabPane>

        <NTabPane name="override" :tab="`${t('tpl.sections.override')} · ${t('tpl.sections.content')}`">
          <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
            <section class="m-panel p-4">
              <h3 class="m-0 mb-1 text-[14px] font-semibold">{{ t('tpl.sections.override') }}</h3>
              <p class="m-0 mb-3 text-[12px] text-ink-3">{{ t('tpl.overrideHint') }}</p>
              <NInput
                v-model:value="draft.override"
                type="textarea"
                class="mono"
                :autosize="{ minRows: 14, maxRows: 40 }"
                :disabled="!canWrite"
                :input-props="{ spellcheck: false }"
              />
            </section>
            <section class="m-panel p-4">
              <h3 class="m-0 mb-1 text-[14px] font-semibold">{{ t('tpl.sections.content') }}</h3>
              <NInput
                v-model:value="draft.content"
                type="textarea"
                class="mono"
                :autosize="{ minRows: 14, maxRows: 40 }"
                :disabled="!canWrite"
                :input-props="{ spellcheck: false }"
              />
            </section>
          </div>
        </NTabPane>

        <NTabPane name="render" :tab="t('tpl.sections.render')">
          <section class="m-panel p-4">
            <NAlert v-if="dirty" type="warning" :show-icon="false" class="mb-3">{{ t('tpl.render.saveFirst') }}</NAlert>
            <div class="mb-3 flex flex-wrap items-end gap-3">
              <div class="flex flex-col gap-1" style="width: 220px">
                <span class="text-[12.5px] text-ink-2">{{ t('tpl.render.format') }}</span>
                <ClientSelect v-model="renderFormat" />
              </div>
              <div class="flex flex-col gap-1" style="width: 240px">
                <span class="text-[12.5px] text-ink-2">{{ t('tpl.render.user') }}</span>
                <RefSelect v-model="renderUser" resource="users" />
              </div>
              <NButton type="primary" secondary :loading="rendering" :disabled="!renderFormat" @click="render">
                <template #icon><Play :size="14" /></template>
                {{ t('tpl.render.run') }}
              </NButton>
            </div>
            <AsyncState
              :loading="rendering && rendered === null"
              :error="renderError"
              :empty="rendered === null && !rendering && !renderError"
              :empty-title="t('tpl.render.empty')"
              empty-hint=""
              :path="`/api/v1/admin/subscription-templates/${id}/render`"
              compact
              @retry="render"
            >
              <template v-if="rendered !== null">
                <CodeBlock :code="rendered" max-height="560px" />
                <div v-if="renderInfo.warnings.length" class="mt-3">
                  <div class="m-eyebrow mb-1">{{ t('sub.warnings') }}</div>
                  <ul class="m-0 list-disc pl-5 text-[12.5px] text-warn">
                    <li v-for="(w, k) in renderInfo.warnings" :key="k">{{ w }}</li>
                  </ul>
                </div>
                <div v-if="renderInfo.filtered.length" class="mt-3">
                  <div class="m-eyebrow mb-1">{{ t('sub.filtered') }} · {{ renderInfo.filtered.length }}</div>
                  <ul class="m-0 flex list-none flex-col gap-0.5 p-0 text-[12.5px]">
                    <li v-for="(x, k) in renderInfo.filtered" :key="k"><span class="font-medium">{{ x.node }}</span> <span class="text-ink-3">{{ x.reason }}</span></li>
                  </ul>
                </div>
              </template>
            </AsyncState>
          </section>
        </NTabPane>
      </NTabs>
    </template>
  </div>
</template>
