import { h, type VNodeChild } from 'vue'
import { NPopover, NTag } from 'naive-ui'
import { Check, Minus } from '@lucide/vue'
import type { MetaField } from '@/api/types'
import { formatBytes, formatLimitRate, formatNumber } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import { toneOf } from '@/utils/status'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'

const dash = () => h('span', { class: 'text-ink-3' }, '—')

function tagList(values: string[], max = 3): VNodeChild {
  if (!values.length) return dash()
  const shown = values.slice(0, max)
  return h('span', { class: 'inline-flex max-w-full flex-wrap items-center gap-1.5' }, [
    ...shown.map((v) =>
      h(
        NTag,
        { size: 'small', bordered: false, class: 'max-w-full', title: v },
        () => h('span', { class: 'block max-w-[260px] truncate leading-[1.45]' }, v),
      ),
    ),
    values.length > max
      ? h('span', { class: 'cursor-default text-[12px] text-ink-3', title: values.join(', ') }, `+${values.length - max}`)
      : null,
  ])
}

/** Renders a field value for tables and detail views, by meta field type. */
const STATUS_FIELDS = new Set(['status', 'state', 'health'])

export function renderValue(field: MetaField, value: unknown): VNodeChild {
  switch (field.type) {
    case 'bool':
      return value
        ? h(Check, { size: 16, class: 'text-ok', 'aria-label': 'yes' })
        : h(Minus, { size: 16, class: 'text-ink-3', 'aria-label': 'no' })
    case 'enum': {
      const v = typeof value === 'string' ? value : ''
      if (!v) return dash()
      const tone = toneOf(v)
      if (tone === 'muted') return h('span', { class: 'text-ink-2' }, enumLabel(v, field.name))
      return h(StatusTag, { value: v, field: field.name })
    }
    case 'ref':
      return field.ref && typeof value === 'string' && value ? h(RefLink, { resource: field.ref, id: value }) : dash()
    case 'refs': {
      const ids = Array.isArray(value) ? (value as string[]) : []
      if (!ids.length || !field.ref) return dash()
      const ref = field.ref
      return h('span', { class: 'inline-flex flex-wrap gap-x-2 gap-y-0.5' }, [
        ...ids.slice(0, 3).map((id) => h(RefLink, { resource: ref, id })),
        ids.length > 3 ? h('span', { class: 'text-[12px] text-ink-3' }, `+${ids.length - 3}`) : null,
      ])
    }
    case 'tags':
    case 'cidrs':
      return tagList(Array.isArray(value) ? (value as string[]) : [])
    case 'datetime':
      return h(TimeText, { value: (value as string | null) ?? null })
    case 'bytes':
      return h('span', { class: 'num' }, typeof value === 'number' ? (value ? formatBytes(value) : '0') : '—')
    case 'bps': {
      if (typeof value !== 'number') return dash()
      // Configured limits (`speed_*_bps`): 0 means unlimited. Measurements
      // (e.g. speed-test `down_bps`): 0 means nothing was measured.
      if (!value && !field.name.startsWith('speed_')) return dash()
      return h('span', { class: 'num' }, formatLimitRate(value))
    }
    case 'int':
    case 'float':
      return h('span', { class: 'num' }, typeof value === 'number' ? formatNumber(value) : '—')
    case 'secret':
      return value ? h('span', { class: 'mono text-ink-3' }, '••••••') : dash()
    case 'json': {
      if (value === null || value === undefined) return dash()
      const size = Array.isArray(value) ? value.length : typeof value === 'object' ? Object.keys(value as object).length : 1
      if (!size) return dash()
      return h(
        NPopover,
        { trigger: 'hover', placement: 'bottom-start', style: 'max-width: 480px' },
        {
          trigger: () =>
            h('span', { class: 'mono cursor-default text-[12px] text-ink-2' }, Array.isArray(value) ? `[${size}]` : `{${size}}`),
          default: () => h(CodeBlock, { code: value, maxHeight: '320px' }),
        },
      )
    }
    case 'text':
    case 'code': {
      const s = typeof value === 'string' ? value : ''
      if (!s) return dash()
      return h('span', { class: 'block max-w-[280px] truncate text-ink-2', title: s }, s)
    }
    default: {
      if (value === null || value === undefined || value === '') return dash()
      // free-form status codes ("valid", "healthy") read as labelled tags, like enums
      if (STATUS_FIELDS.has(field.name) && typeof value === 'string') return renderValue({ ...field, type: 'enum' }, value)
      const s = String(value)
      return h('span', { class: 'block max-w-[320px] truncate', title: s }, s)
    }
  }
}
