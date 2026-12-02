// Conversion between a permission list (role permissions / token scopes) and
// the matrix editor state. Mirrors internal/auth/rbac.go semantics:
// "*" grants everything, "x:*" every action on x, "x:write" implies "x:read".

export type PermLevel = 'none' | 'read' | 'write' | 'all'

export interface PermMatrix {
  /** "*" — full access. */
  superuser: boolean
  /** Level per resource. */
  levels: Record<string, PermLevel>
  /** Special action permissions such as "servers:exec_task". */
  special: Record<string, boolean>
  /** Entries the matrix does not model; kept untouched. */
  extra: string[]
}

export function resourceOf(perm: string): string {
  const i = perm.indexOf(':')
  return i < 0 ? perm : perm.slice(0, i)
}

export function toMatrix(
  list: readonly string[] | null | undefined,
  resources: readonly string[],
  special: readonly string[],
): PermMatrix {
  const set = new Set((list ?? []).map((p) => p.trim()).filter(Boolean))
  const levels: Record<string, PermLevel> = {}
  const known = new Set<string>(['*'])
  for (const r of resources) {
    known.add(`${r}:*`)
    known.add(`${r}:write`)
    known.add(`${r}:read`)
    levels[r] = set.has(`${r}:*`) ? 'all' : set.has(`${r}:write`) ? 'write' : set.has(`${r}:read`) ? 'read' : 'none'
  }
  const sp: Record<string, boolean> = {}
  for (const p of special) {
    known.add(p)
    sp[p] = set.has(p)
  }
  return {
    superuser: set.has('*'),
    levels,
    special: sp,
    extra: [...set].filter((p) => !known.has(p)),
  }
}

/** True when the special permission is implied by its resource row ("x:*"). */
export function specialImplied(m: PermMatrix, perm: string): boolean {
  return m.superuser || m.levels[resourceOf(perm)] === 'all'
}

export function fromMatrix(m: PermMatrix, resources: readonly string[], special: readonly string[]): string[] {
  if (m.superuser) return ['*']
  const out: string[] = []
  for (const r of resources) {
    switch (m.levels[r] ?? 'none') {
      case 'read':
        out.push(`${r}:read`)
        break
      case 'write':
        // explicit read keeps the list readable; write implies it anyway
        out.push(`${r}:read`, `${r}:write`)
        break
      case 'all':
        out.push(`${r}:*`)
        break
      default:
        break
    }
  }
  for (const p of special) {
    if (m.special[p] && !specialImplied(m, p)) out.push(p)
  }
  for (const p of m.extra) if (!out.includes(p)) out.push(p)
  return out
}

/** Permission a granter must hold to assign `level` on `resource`. */
export function requiredFor(resource: string, level: PermLevel): string | null {
  switch (level) {
    case 'read':
      return `${resource}:read`
    case 'write':
      return `${resource}:write`
    case 'all':
      return `${resource}:*`
    default:
      return null
  }
}

/** Counts granted resources (for compact summaries). */
export function matrixSummary(m: PermMatrix): { read: number; write: number; all: number; special: number } {
  const s = { read: 0, write: 0, all: 0, special: 0 }
  for (const l of Object.values(m.levels)) {
    if (l === 'read') s.read++
    else if (l === 'write') s.write++
    else if (l === 'all') s.all++
  }
  s.special = Object.values(m.special).filter(Boolean).length
  return s
}
