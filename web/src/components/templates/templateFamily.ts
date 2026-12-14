export interface TemplateFamilyItem {
  id: string
  name: string
  format: string
  mine?: boolean
}

const CLIENT_TOKEN =
  /^(clash(\s*meta)?|mihomo(\s+[\d.+]+)?|sing-?box(\s+[\d.+]+)?|surge(\s+\d+)?|loon|quantumult\s*x|quanx|qx|stash|shadowrocket|v2rayn?)$/i

/**
 * Splits a template name like `"全分流（Mihomo · Fake-IP）"` into its base
 * family (`"全分流"`) and non-client variant qualifier (`"Fake-IP"`).
 * Pure client suffixes like `"分地区（Surge）"` or `"基础分流（sing-box 1.14+）"`
 * produce an empty qualifier (`""`).
 */
export function parseTemplateName(name: string): { base: string; qualifier: string } {
  const trimmed = name.trim()
  const m = /^(.*?)\s*[（(]([^）)]+)[）)]\s*$/.exec(trimmed)
  if (!m) return { base: trimmed, qualifier: '' }
  const base = m[1]!.trim() || trimmed
  const tokens = m[2]!
    .split(/\s*[·,/|]\s*/)
    .map((s) => s.trim())
    .filter((s) => s.length > 0 && !CLIENT_TOKEN.test(s))
  return { base, qualifier: tokens.join(' · ') }
}

/**
 * Groups templates into selectable unified families.
 * - Cross-client siblings without same-format collisions (e.g. `"分地区（fake-ip）"`,
 *   `"分地区（Surge）"`, `"分地区（Loon）"`) merge into one family `"分地区"`.
 * - Distinct variants of the same client format (e.g. `"全分流（Mihomo · Fake-IP）"`
 *   and `"全分流（Mihomo · Redir-Host）"`, or `"全分流（fake-ip）"` and
 *   `"全分流（redir-host）"`) remain separate selectable families
 *   (`"全分流（Fake-IP）"` vs `"全分流（Redir-Host）"`), inheriting any shared
 *   non-colliding client formats under the same base family.
 */
export function buildTemplateFamilies<T extends TemplateFamilyItem>(templates: readonly T[]): Map<string, Map<string, T>> {
  const sorted = [...templates].sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'))
  const byBase = new Map<string, T[]>()
  for (const x of sorted) {
    const { base } = parseTemplateName(x.name)
    const key = `${x.mine ? '★ ' : ''}${base}`
    const list = byBase.get(key)
    if (list) list.push(x)
    else byBase.set(key, [x])
  }

  const out = new Map<string, Map<string, T>>()
  for (const [baseKey, items] of byBase) {
    const byFormat = new Map<string, T[]>()
    for (const x of items) {
      const list = byFormat.get(x.format)
      if (list) list.push(x)
      else byFormat.set(x.format, [x])
    }

    const collidingFormats = [...byFormat.entries()].filter(([, list]) => list.length > 1)
    if (collidingFormats.length === 0) {
      const single = new Map<string, T>()
      for (const [fmt, list] of byFormat) single.set(fmt, list[0]!)
      out.set(baseKey, single)
      continue
    }

    // Shared formats that have only one template under this base family
    const shared = new Map<string, T>()
    for (const [fmt, list] of byFormat) {
      if (list.length === 1) shared.set(fmt, list[0]!)
    }

    // Group colliding items by their non-client qualifier (falling back to full name if needed)
    const prefix = items[0]?.mine ? '★ ' : ''
    for (const [, list] of collidingFormats) {
      for (const x of list) {
        const { base, qualifier } = parseTemplateName(x.name)
        let famName = qualifier ? `${prefix}${base}（${qualifier}）` : `${prefix}${x.name.trim()}`
        const existing = out.get(famName)
        if (existing && existing.has(x.format) && existing.get(x.format)!.id !== x.id) {
          famName = `${prefix}${x.name.trim()}`
        }
        const famMap = out.get(famName) ?? new Map<string, T>(shared)
        famMap.set(x.format, x)
        out.set(famName, famMap)
      }
    }
  }
  return out
}

/** Formats a concise summary label for a subscription's chosen template IDs. */
export function summarizeChosenTemplates(chosenIds: readonly string[], templates: readonly TemplateFamilyItem[]): string {
  const families = buildTemplateFamilies(templates)
  const chosenSet = new Set(chosenIds.filter(Boolean))
  if (!chosenSet.size) return ''

  // Check if chosen IDs match a single unified family
  for (const [fam, byFormat] of families) {
    const ids = [...byFormat.values()].map((x) => x.id)
    if (ids.length === chosenSet.size && ids.every((id) => chosenSet.has(id))) {
      return fam.replace(/^★\s*/, '')
    }
  }

  const labels: string[] = []
  for (const id of chosenIds) {
    const tpl = templates.find((x) => x.id === id)
    if (!tpl) continue
    const { base, qualifier } = parseTemplateName(tpl.name)
    const sameFormatSiblings = templates.filter((x) => x.format === tpl.format && parseTemplateName(x.name).base === base)
    const label = sameFormatSiblings.length > 1 && qualifier ? `${base}（${qualifier}）` : base
    if (!labels.includes(label)) labels.push(label)
  }
  return labels.join(' · ')
}
