<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NFormItem, NInput, NModal, NSelect } from 'naive-ui'
import { Eye } from '@lucide/vue'
import type { Announcement, ResourceRow } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'
import { announcementState, audienceResource } from '@/components/billing/announcement'

const props = withDefaults(defineProps<{ embedded?: boolean }>(), { embedded: false })
const { t } = useI18n()
const asAnn = (r: ResourceRow) => r as unknown as Announcement

const previewing = ref<Announcement | null>(null)

const STATE_TONE = { live: 'ok', scheduled: 'info', expired: 'muted', hidden: 'muted' } as const

const overrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 640,
  columns: {
    audience: {
      render: (r) => {
        const a = asAnn(r)
        if (!a.audience || a.audience === 'all') return h('span', { class: 'text-ink-2' }, t('ann.audienceAll'))
        return h('span', { class: 'text-ink-2' }, [
          enumLabel(a.audience),
          h('span', { class: 'ml-1 text-[12px] text-ink-3' }, t('ann.audienceCount', { n: (a.audience_ids ?? []).length })),
        ])
      },
    },
  },
  extraColumns: [
    {
      key: 'state',
      title: t('fields.status'),
      width: 110,
      render: (r) => {
        const s = announcementState(asAnn(r))
        return h(StatusTag, { value: s, tone: STATE_TONE[s], label: t(`ann.state.${s}`) })
      },
    },
  ],
  rowActions: [{ key: 'preview', label: t('ann.preview'), icon: Eye, handler: (row) => (previewing.value = asAnn(row)) }],
  form: {
    content: {
      help: t('ann.plainTextHint'),
      render: (ctx: FormFieldContext) =>
        h(NInput, {
          type: 'textarea',
          value: (ctx.model.content as string) ?? '',
          autosize: { minRows: 6, maxRows: 18 },
          onUpdateValue: (v: string) => (ctx.model.content = v),
        }),
    },
    audience: {
      render: (ctx: FormFieldContext) =>
        h(NSelect, {
          value: (ctx.model.audience as string) || null,
          options: (ctx.field.enum ?? ['all', 'plan', 'group']).map((v) => ({ label: enumLabel(v), value: v })),
          onUpdateValue: (v: string) => {
            if (v !== ctx.model.audience) ctx.model.audience_ids = []
            ctx.model.audience = v
          },
        }),
    },
    audience_ids: {
      hidden: (ctx: FormFieldContext) => !audienceResource(ctx.model.audience as string),
      render: (ctx: FormFieldContext) =>
        h(RefSelect, {
          key: audienceResource(ctx.model.audience as string) ?? 'none',
          resource: audienceResource(ctx.model.audience as string) ?? 'plans',
          multiple: true,
          modelValue: (ctx.model.audience_ids as string[] | null) ?? [],
          'onUpdate:modelValue': (v: string | string[] | null) => (ctx.model.audience_ids = Array.isArray(v) ? v : []),
        }),
    },
  },
  formExtra: ({ model }) =>
    (model.content as string)
      ? h(NFormItem, { label: t('ann.preview'), showRequireMark: false }, () =>
          h('div', { class: 'w-full rounded-md border border-line bg-surface-2 px-4 py-3' }, [
            h('div', { class: 'mb-2 text-[15px] font-semibold' }, (model.title as string) || '—'),
            h('div', { class: 'm-prewrap text-[13.5px] leading-relaxed text-ink-2' }, model.content as string),
          ]),
        )
      : null,
}))
</script>

<template>
  <div>
    <ResourcePage resource="announcements" :embedded="props.embedded" :overrides="overrides" />
    <NModal
      :show="!!previewing"
      preset="card"
      :title="t('ann.previewTitle')"
      style="width: min(640px, calc(100vw - 32px))"
      @update:show="(v: boolean) => (previewing = v ? previewing : null)"
    >
      <article v-if="previewing">
        <div class="mb-1 flex flex-wrap items-center gap-2">
          <h2 class="m-0 text-[18px] font-semibold">{{ previewing.title }}</h2>
          <StatusTag
            :value="announcementState(previewing)"
            :tone="STATE_TONE[announcementState(previewing)]"
            :label="t(`ann.state.${announcementState(previewing)}`)"
          />
        </div>
        <div class="mb-4 flex flex-wrap gap-x-4 text-[12px] text-ink-3">
          <span>{{ t('fields.published_at') }} · <TimeText :value="previewing.published_at" mode="absolute" /></span>
          <span v-if="previewing.expires_at">{{ t('fields.expires_at') }} · <TimeText :value="previewing.expires_at" mode="absolute" /></span>
        </div>
        <div class="m-prewrap text-[14px] leading-relaxed">{{ previewing.content }}</div>
      </article>
    </NModal>
  </div>
</template>
