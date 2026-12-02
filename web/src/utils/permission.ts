// Mirrors internal/auth/rbac.go PermSet.Has:
//   "*" grants everything; "x:*" grants every action on x;
//   "x:write" implies "x:read".

export type PermissionList = readonly string[] | null | undefined

export function hasPermission(perms: PermissionList, perm: string): boolean {
  if (!perms || !perm) return false
  const set = new Set(perms.map((p) => p.trim()))
  if (set.has('*') || set.has(perm)) return true
  const idx = perm.indexOf(':')
  if (idx < 0) return false
  const res = perm.slice(0, idx)
  const act = perm.slice(idx + 1)
  if (set.has(`${res}:*`)) return true
  if (act === 'read' && set.has(`${res}:write`)) return true
  return false
}

/** True when every permission is granted. */
export function hasAll(perms: PermissionList, required: readonly string[]): boolean {
  return required.every((p) => hasPermission(perms, p))
}

/** True when at least one permission is granted (empty list → true). */
export function hasAny(perms: PermissionList, required: readonly string[]): boolean {
  return required.length === 0 || required.some((p) => hasPermission(perms, p))
}

export function readPerm(resourcePerm: string): string {
  return `${resourcePerm}:read`
}

export function writePerm(resourcePerm: string): string {
  return `${resourcePerm}:write`
}
