<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { NSelect } from 'naive-ui'
import { PlugZap } from '@lucide/vue'
import type { ResourceRow } from '@/api/types'
import { DNS_PROVIDER_FIELDS, DNS_PROVIDER_KINDS, configApi, summarizeResult } from '@/api/config'
import { feedback } from '@/services/feedback'
import { tOr } from '@/i18n'
import { enumLabel } from '@/utils/labels'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { FormFieldContext, FormModel, ResourceOverrides } from '@/components/resource/types'
import KindConfigEditor from '@/components/config/KindConfigEditor.vue'
import { defaultConfig, normalizeConfig } from '@/components/config/configHelpers'

const { t } = useI18n()

/** Custom inputs honour the meta's create-only (immutable) flag. */
const locked = (ctx: FormFieldContext) => ctx.mode === 'edit' && !!ctx.field.immutable

const kindFields = (kind: unknown) => DNS_PROVIDER_FIELDS[String(kind)] ?? []
const credLabel = (kind: unknown, name: string) => tOr(`dnsp.cred.${String(kind)}.${name}`, name)
const credHint = (kind: unknown, name: string) => tOr(`dnsp.credHint.${String(kind)}.${name}`, '') || undefined
const credsOf = (v: unknown) => (v && typeof v === 'object' ? (v as Record<string, string>) : null)

function setKind(model: FormModel, kind: string) {
  if (model.kind === kind) return
  model.kind = kind
  model.credentials = defaultConfig(kindFields(kind))
}

const providerOverrides = computed<ResourceOverrides>(() => ({
  defaults: () => ({ kind: 'cloudflare', credentials: defaultConfig(kindFields('cloudflare')), allowed_zones: [] }),
  form: {
    kind: {
      render: (ctx) =>
        h(NSelect, {
          value: (ctx.model.kind as string) || null,
          options: DNS_PROVIDER_KINDS.map((k) => ({ label: enumLabel(k), value: k })),
          disabled: locked(ctx),
          'onUpdate:value': (v: string) => setKind(ctx.model, v),
        }),
    },
    credentials: {
      render: ({ model }) =>
        h(KindConfigEditor, {
          fields: kindFields(model.kind),
          modelValue: normalizeConfig(kindFields(model.kind), credsOf(model.credentials)),
          labelOf: (n: string) => credLabel(model.kind, n),
          hintOf: (n: string) => credHint(model.kind, n),
          'onUpdate:modelValue': (v: Record<string, string>) => (model.credentials = v),
        }),
    },
    allowed_zones: { help: t('dnsp.allowedZonesHint') },
  },
  rowActions: [
    {
      key: 'test',
      label: t('dnsp.test'),
      icon: PlugZap,
      perm: 'dns:write',
      handler: async (row: ResourceRow) => {
        const r = await configApi.testDnsProvider(row.id)
        if (r && r.ok === false) {
          feedback.error(typeof r.error === 'string' && r.error ? r.error : t('common.failed'))
          return
        }
        const summary = summarizeResult(r)
        feedback.success(summary ? `${t('dnsp.testOk')} · ${summary}` : t('dnsp.testOk'))
      },
    },
  ],
}))
</script>

<template>
  <ResourcePage
    resource="dns-providers"
    :title="t('nav.items.dnsProviders')"
    :overrides="providerOverrides"
  />
</template>
