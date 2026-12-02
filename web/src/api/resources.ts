import { adminApi, type Query } from './index'
import type { BatchRequest, BatchResultItem, Paged, Reference, ResourceRow } from './types'

/** Generic CRUD calls for any resource registered with internal/crud. */
export const resourceApi = {
  list<T = ResourceRow>(res: string, query?: Query, signal?: AbortSignal): Promise<Paged<T>> {
    return adminApi.page<T>(`/${res}`, query, { signal })
  },
  get<T = ResourceRow>(res: string, id: string, signal?: AbortSignal): Promise<T> {
    return adminApi.get<T>(`/${res}/${encodeURIComponent(id)}`, undefined, { signal })
  },
  create<T = ResourceRow>(res: string, body: Record<string, unknown>): Promise<T> {
    return adminApi.post<T>(`/${res}`, body)
  },
  update<T = ResourceRow>(res: string, id: string, patch: Record<string, unknown>): Promise<T> {
    return adminApi.patch<T>(`/${res}/${encodeURIComponent(id)}`, patch)
  },
  remove(res: string, id: string): Promise<null> {
    return adminApi.del(`/${res}/${encodeURIComponent(id)}`)
  },
  batch<T = BatchResultItem[]>(res: string, req: BatchRequest): Promise<T> {
    return adminApi.post<T>(`/${res}/batch`, req)
  },
  async references(res: string, id: string): Promise<Reference[]> {
    return (await adminApi.get<Reference[] | null>(`/${res}/${encodeURIComponent(id)}/references`)) ?? []
  },
  /** Loads every row (pages of 200) — only for small resources such as groups. */
  async all<T = ResourceRow>(res: string, query?: Query, max = 2000): Promise<T[]> {
    const out: T[] = []
    for (let page = 1; out.length < max; page++) {
      const r = await adminApi.page<T>(`/${res}`, { ...query, page, page_size: 200 })
      out.push(...r.items)
      if (r.items.length < 200 || out.length >= r.meta.total) break
    }
    return out
  },
}
