import { h, ref, type VNodeChild } from 'vue'
import { i18n } from '@/i18n'
import { getDialog } from '@/services/feedback'

/**
 * Promise-based prompt dialog. `render` receives a value ref and an
 * update function; resolves the value on confirm, or undefined on cancel.
 */
export function promptValue<T>(opts: {
  title: string
  hint?: string
  initial: T
  render: (value: T, set: (v: T) => void) => VNodeChild
  valid?: (v: T) => boolean
}): Promise<T | undefined> {
  const dialog = getDialog()
  return new Promise((resolve) => {
    if (!dialog) {
      resolve(undefined)
      return
    }
    const value = ref(opts.initial) as { value: T }
    let settled = false
    const done = (v: T | undefined) => {
      if (!settled) {
        settled = true
        resolve(v)
      }
    }
    const set = (v: T) => {
      value.value = v
      d.positiveButtonProps = { disabled: opts.valid ? !opts.valid(v) : false }
    }
    const d = dialog.create({
      title: opts.title,
      showIcon: false,
      style: 'width: min(480px, calc(100vw - 32px))',
      content: () =>
        h('div', { class: 'flex flex-col gap-3 pt-1' }, [
          opts.hint ? h('p', { class: 'm-0 text-[12.5px] text-ink-3' }, opts.hint) : null,
          opts.render(value.value, set),
        ]),
      positiveText: i18n.global.t('common.confirm'),
      negativeText: i18n.global.t('common.cancel'),
      positiveButtonProps: { disabled: opts.valid ? !opts.valid(opts.initial) : false },
      onPositiveClick: () => done(value.value),
      closable: false,
      onNegativeClick: () => done(undefined),
      onEsc: () => done(undefined),
      onMaskClick: () => done(undefined),
    })
  })
}
