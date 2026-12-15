import { h } from 'vue'
import { CircleX, Eye } from '@lucide/vue'
import type { AgentTask, ResourceRow } from '@/api/types'
import { i18n } from '@/i18n'
import type { ResourceOverrides } from '@/components/resource/types'
import TimeText from '@/components/common/TimeText.vue'
import TaskProgress from './TaskProgress.vue'
import { isTaskTerminal } from './metrics'
import { taskKindLabel } from './labels'

const t = (k: string) => i18n.global.t(k)
const asTask = (row: ResourceRow) => row as unknown as AgentTask

/**
 * ResourcePage overrides for the read-only `tasks` resource: live status /
 * progress overlay, a details drawer and cancellation.
 */
export function buildTaskOverrides(opts: {
  merge: (row: AgentTask) => AgentTask
  open: (row: AgentTask) => void
  cancel: (row: AgentTask) => unknown
  hideServer?: boolean
}): ResourceOverrides {
  return {
    titleField: 'kind',
    // `?open=<id>` and the generic edit entry points open the details drawer
    edit: (row) => opts.open(asTask(row)),
    canEdit: false,
    columnOrder: ['kind', 'server_id', 'status', 'message', 'started_at', 'finished_at'],
    columns: {
      kind: {
        title: t('task.kind'),
        render: (row) => {
          const task = asTask(row)
          return h('div', { class: 'flex min-w-0 flex-col' }, [
            h(
              'a',
              {
                href: '#',
                class: 'm-link truncate font-medium',
                onClick: (e: MouseEvent) => {
                  e.preventDefault()
                  opts.open(task)
                },
              },
              taskKindLabel(task.kind),
            ),
            h('span', { class: 'mono truncate text-[11px] text-ink-3' }, task.kind),
          ])
        },
      },
      server_id: { hidden: !!opts.hideServer },
      status: {
        width: 210,
        render: (row) => {
          const m = opts.merge(asTask(row))
          return h(TaskProgress, { status: m.status, progress: m.progress })
        },
      },
      message: {
        render: (row) => {
          const m = opts.merge(asTask(row))
          const text = m.error || m.message
          return text
            ? h('span', { class: ['block max-w-[320px] truncate', m.error ? 'text-bad' : 'text-ink-2'], title: text }, text)
            : h('span', { class: 'text-ink-3' }, '—')
        },
      },
    },
    extraColumns: [
      {
        key: '__created',
        title: t('task.created'),
        width: 130,
        after: 'status',
        render: (row) => h(TimeText, { value: asTask(row).created_at }),
      },
    ],
    rowActions: [
      { key: 'open', label: t('task.open'), icon: Eye, handler: (row) => opts.open(asTask(row)) },
      {
        key: 'cancel',
        label: t('task.cancel'),
        icon: CircleX,
        danger: true,
        perm: 'tasks:write',
        show: (row) => !isTaskTerminal(opts.merge(asTask(row)).status),
        handler: (row) => opts.cancel(asTask(row)),
      },
    ],
  }
}
