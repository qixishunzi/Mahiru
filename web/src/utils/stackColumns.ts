import { h, type VNodeChild } from 'vue'
import type { DataTableColumn, DataTableColumns } from 'naive-ui'

// Phones: a wide table becomes one column of cards. The first data column
// (or `primary`) is the card's title line, `actions` sits at the bottom, and
// every other column is a small "label / value" pair in two columns. Expand
// and selection columns stay as they are.
interface Col<T> {
  key?: string | number
  type?: string
  title?: unknown
  children?: unknown
  render?: (row: T, index: number) => VNodeChild
}

function titleOf<T>(c: Col<T>): string {
  const t = c.title
  if (typeof t === 'function') return String((t as (c: unknown) => unknown)(c) ?? '')
  return t == null ? '' : String(t)
}

function cell<T>(c: Col<T>, row: T, i: number): VNodeChild {
  if (c.render) return c.render(row, i)
  const v = (row as Record<string, unknown>)[String(c.key)]
  return v === undefined || v === null || v === '' ? '—' : String(v)
}

export function stackColumns<T>(columns: DataTableColumns<T>, opts: { primary?: string; actions?: string } = {}): DataTableColumns<T> {
  const all = columns as unknown as Col<T>[]
  const special = all.filter((c) => c.type === 'expand' || c.type === 'selection')
  const data = all.filter((c) => !special.includes(c) && !c.children)
  const actionsKey = opts.actions ?? 'actions'
  const primary = data.find((c) => c.key === opts.primary) ?? data.find((c) => c.key !== actionsKey)
  const actions = data.find((c) => c.key === actionsKey)
  const rest = data.filter((c) => c !== primary && c !== actions)
  return [
    ...(special as unknown as DataTableColumns<T>),
    {
      key: '__stack',
      title: primary ? titleOf(primary) : '',
      render: (row: T, i: number) =>
        h('div', { class: 'flex min-w-0 flex-col gap-2.5 py-2' }, [
          primary ? h('div', { class: 'min-w-0 font-medium' }, [cell(primary, row, i)]) : null,
          rest.length
            ? h(
                'dl',
                { class: 'm-0 grid grid-cols-2 gap-x-3 gap-y-1.5' },
                rest.map((c) =>
                  h('div', { class: 'min-w-0' }, [
                    h('dt', { class: 'text-[11.5px] text-ink-3' }, titleOf(c)),
                    h('dd', { class: 'm-0 min-w-0 break-words text-[12.5px]' }, [cell(c, row, i)]),
                  ]),
                ),
              )
            : null,
          actions ? h('div', { class: 'flex flex-wrap justify-end gap-1' }, [cell(actions, row, i)]) : null,
        ]),
    } as DataTableColumn<T>,
  ]
}
