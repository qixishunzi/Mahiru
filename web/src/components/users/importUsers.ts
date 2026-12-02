// Parses the user import text: a JSON array of objects or CSV with a header
// row. Recognised columns map to POST /users/import rows.
import type { CreateUserInput } from '@/api/users'

export const IMPORT_COLUMNS = ['username', 'email', 'password', 'plan_id', 'remark'] as const

export interface ImportParse {
  rows: CreateUserInput[]
  /** 1-based line numbers (CSV) or array indexes (JSON) that were skipped, with the reason code. */
  skipped: { at: number; reason: 'no_username' | 'bad_row' }[]
  error: 'empty' | 'invalid_json' | 'no_header' | null
}

function pick(obj: Record<string, unknown>): CreateUserInput | null {
  const username = typeof obj.username === 'string' ? obj.username.trim() : ''
  if (!username) return null
  const row: CreateUserInput = { username }
  for (const k of ['email', 'password', 'plan_id', 'remark'] as const) {
    const v = obj[k]
    if (typeof v === 'string' && v.trim()) row[k] = k === 'password' ? v : v.trim()
  }
  return row
}

/** Splits one CSV line honouring double quotes ("a,b" and "" escapes). */
export function splitCsvLine(line: string): string[] {
  const out: string[] = []
  let cur = ''
  let quoted = false
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]!
    if (quoted) {
      if (ch === '"' && line[i + 1] === '"') {
        cur += '"'
        i++
      } else if (ch === '"') quoted = false
      else cur += ch
    } else if (ch === '"') quoted = true
    else if (ch === ',') {
      out.push(cur)
      cur = ''
    } else cur += ch
  }
  out.push(cur)
  return out.map((s) => s.trim())
}

export function parseUserImport(text: string): ImportParse {
  const src = text.trim()
  const res: ImportParse = { rows: [], skipped: [], error: null }
  if (!src) return { ...res, error: 'empty' }
  if (src.startsWith('[')) {
    let data: unknown
    try {
      data = JSON.parse(src)
    } catch {
      return { ...res, error: 'invalid_json' }
    }
    if (!Array.isArray(data)) return { ...res, error: 'invalid_json' }
    data.forEach((item, i) => {
      if (!item || typeof item !== 'object' || Array.isArray(item)) {
        res.skipped.push({ at: i + 1, reason: 'bad_row' })
        return
      }
      const row = pick(item as Record<string, unknown>)
      if (row) res.rows.push(row)
      else res.skipped.push({ at: i + 1, reason: 'no_username' })
    })
    return res
  }
  const lines = src.split(/\r?\n/)
  const header = splitCsvLine(lines[0]!).map((h) => h.toLowerCase())
  if (!header.includes('username')) return { ...res, error: 'no_header' }
  lines.slice(1).forEach((line, i) => {
    if (!line.trim()) return
    const cells = splitCsvLine(line)
    const obj: Record<string, unknown> = {}
    header.forEach((h, j) => {
      if ((IMPORT_COLUMNS as readonly string[]).includes(h)) obj[h] = cells[j] ?? ''
    })
    const row = pick(obj)
    if (row) res.rows.push(row)
    else res.skipped.push({ at: i + 2, reason: 'no_username' })
  })
  return res
}
