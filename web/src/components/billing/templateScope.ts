/** Resource referenced by a subscription template scope ("plan" → plans, "user" → users). */
export function templateScopeResource(scope: string | null | undefined): string | null {
  if (scope === 'plan') return 'plans'
  if (scope === 'user') return 'users'
  return null
}

/** Fields edited in the template editor (in addition to the generic ones). */
export const TEMPLATE_EDITOR_FIELDS = [
  'name',
  'client',
  'scope',
  'scope_id',
  'parent_id',
  'groups',
  'rules',
  'rule_sets',
  'dns',
  'override',
  'content',
  'is_default',
  'remark',
] as const

export type TemplateEditorField = (typeof TEMPLATE_EDITOR_FIELDS)[number]

/**
 * Builds a PATCH body from the changed editor fields. When `declared` is set,
 * fields the backend does not declare are left out (the CRUD engine rejects
 * unknown fields).
 */
export function templatePatch(
  draft: Record<string, unknown>,
  original: Record<string, unknown>,
  declared: ReadonlySet<string> | null,
): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const k of TEMPLATE_EDITOR_FIELDS) {
    if (declared && !declared.has(k)) continue
    if (JSON.stringify(draft[k] ?? null) !== JSON.stringify(original[k] ?? null)) out[k] = draft[k]
  }
  return out
}
