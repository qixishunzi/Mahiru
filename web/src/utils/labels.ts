import { i18n, tOr } from '@/i18n'
import { isApiError } from '@/api/client'
import { humanize } from './format'

/** Label of a resource field (`fields.<name>`), falling back to a humanized name. */
export function fieldLabel(name: string): string {
  if (!name) return ''
  const safe = name.replace(/\./g, '_')
  return tOr(`fields.${safe}`, humanize(name.split('.').pop() ?? name))
}

/** Label of an enum value; field specific labels (`enumf.<field>.<value>`) win. */
export function enumLabel(value: string | null | undefined, field?: string): string {
  if (value === null || value === undefined || value === '') return ''
  // dotted codes are task kinds (core.restart) or audit actions (users.update)
  if (value.includes('.')) return dottedLabel(value)
  if (field && !field.includes('.')) {
    const k = `enumf.${field}.${value}`
    if (i18n.global.te(k) || i18n.global.te(k, 'en')) return i18n.global.t(k)
  }
  return tOr(`enum.${value}`, value)
}

/** Display name of a resource type (`resources.<name>`). */
export function resourceLabel(name: string): string {
  return tOr(`resources.${name}`, humanize(name))
}

/** Human readable message for an error, localized by error code when possible. */
export function errorMessage(err: unknown): string {
  if (isApiError(err)) {
    const known = `errors.${err.code}`
    const head = i18n.global.te(known) ? i18n.global.t(known) : ''
    if (err.code === 'validation_failed' && err.details.length) {
      return err.details.map((d) => `${fieldLabel(d.field)}: ${d.message}`).join('；')
    }
    if (head && err.message && err.message !== err.code && !head.includes(err.message)) {
      // keep the server message: it is specific ("cannot delete the last active super administrator")
      return `${head}：${err.message}`
    }
    return head || err.message
  }
  if (err instanceof Error) return err.message
  return String(err)
}

/** "core.restart" → task kind name; "users.reset_password" → "用户 · 重置密码"; unknown codes stay as they are. */
export function dottedLabel(code: string): string {
  const kind = `task.kinds.${code.replace(/[.-]/g, '_')}`
  if (i18n.global.te(kind) || i18n.global.te(kind, 'en')) return i18n.global.t(kind)
  return auditActionLabel(code)
}

/** Audit action code ("plans.update") as words; the raw code when the verb is unknown. */
export function auditActionLabel(code: string): string {
  const i = code.lastIndexOf('.')
  if (i <= 0) return code
  const res = code.slice(0, i)
  const verb = code.slice(i + 1)
  const vk = `logs.verbs.${verb.replace(/-/g, '_')}`
  if (!(i18n.global.te(vk) || i18n.global.te(vk, 'en'))) return code
  // resource names are keyed as in the API ("forward-chains"); a few areas (auth, settings) are not resources
  const rk = `resources.${res}`
  const resName = i18n.global.te(rk) || i18n.global.te(rk, 'en') ? i18n.global.t(rk) : tOr(`logs.areas.${res}`, res)
  const verbName = i18n.global.t(vk)
  return resName === verbName ? verbName : `${resName} · ${verbName}`
}
