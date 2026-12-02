import { h } from 'vue'
import type { DialogApi, MessageApi, NotificationApi } from 'naive-ui'
import { i18n } from '@/i18n'
import { isApiError } from '@/api/client'
import { errorMessage } from '@/utils/labels'
import { copyText } from '@/utils/browser'

// Bridges Naive UI's message/notification/dialog providers to plain modules
// so stores, composables and handlers can report results uniformly.

let message: MessageApi | null = null
let notification: NotificationApi | null = null
let dialog: DialogApi | null = null

export function registerFeedback(m: MessageApi, n: NotificationApi, d: DialogApi): void {
  message = m
  notification = n
  dialog = d
}

export function getDialog(): DialogApi | null {
  return dialog
}

const t = (k: string, v?: Record<string, unknown>) => (v ? i18n.global.t(k, v) : i18n.global.t(k))

export const feedback = {
  success(text: string) {
    message?.success(text)
  },
  info(text: string) {
    message?.info(text)
  },
  warning(text: string) {
    message?.warning(text)
  },
  error(text: string) {
    message?.error(text)
  },
}

/**
 * Shows an error notification. API errors include the localized code, the
 * server message and the request id (selectable and copyable) when present.
 */
export function reportError(err: unknown, title?: string): void {
  if (err instanceof DOMException && err.name === 'AbortError') return
  const content = errorMessage(err)
  const rid = isApiError(err) ? err.requestId : null
  if (!notification) {
    console.error(err)
    return
  }
  notification.error({
    title: title ?? t('errors.generic'),
    duration: rid ? 12000 : 6000,
    keepAliveOnHover: true,
    content: () =>
      h('div', { style: 'display:flex;flex-direction:column;gap:6px;max-width:340px' }, [
        h('div', { class: 'm-prewrap' }, content),
        rid
          ? h('div', { style: 'display:flex;align-items:center;gap:8px;font-size:12px;opacity:.75' }, [
              h('span', { class: 'mono', style: 'user-select:all' }, t('errors.requestId', { id: rid })),
              h(
                'a',
                {
                  href: '#',
                  class: 'm-link',
                  onClick: (e: MouseEvent) => {
                    e.preventDefault()
                    void copyText(rid).then((ok) => ok && message?.success(t('common.copied')))
                  },
                },
                t('errors.copyRequestId'),
              ),
            ])
          : null,
      ]),
  })
}

/** Promise-based confirmation dialog. */
export function confirmDialog(opts: {
  title?: string
  content: string
  positiveText?: string
  negativeText?: string
  danger?: boolean
}): Promise<boolean> {
  return new Promise((resolve) => {
    if (!dialog) {
      resolve(window.confirm(opts.content))
      return
    }
    const fn = opts.danger ? dialog.error : dialog.warning
    fn({
      title: opts.title ?? t('common.confirmTitle'),
      content: opts.content,
      positiveText: opts.positiveText ?? t('common.confirm'),
      negativeText: opts.negativeText ?? t('common.cancel'),
      // no × in the corner: 取消, Esc or a click outside cancel
      closable: false,
      onPositiveClick: () => resolve(true),
      onNegativeClick: () => resolve(false),
      onEsc: () => resolve(false),
      onMaskClick: () => resolve(false),
    })
  })
}

/** Runs an action with success/error feedback; returns the result or null on failure. */
export async function withFeedback<T>(fn: () => Promise<T>, successText?: string, errorTitle?: string): Promise<T | null> {
  try {
    const r = await fn()
    if (successText) feedback.success(successText)
    return r
  } catch (e) {
    reportError(e, errorTitle)
    return null
  }
}
