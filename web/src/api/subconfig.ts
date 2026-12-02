import { adminApi, userApi } from './index'

// 编辑配置 / 编辑节点: a subscription's own Mihomo / Clash config and its
// proxy groups (administrators: any subscription; users: their own).
export interface SubGroup {
  name: string
  type: string
  proxies: string[]
  include_all: boolean
  /** the group also picks nodes by name (shown, kept as it is) */
  filter?: string
}

export interface SubConfigApi {
  config: (id: string) => Promise<{ content: string; own: boolean }>
  saveConfig: (id: string, content: string) => Promise<unknown>
  resetConfig: (id: string) => Promise<unknown>
  groups: (id: string) => Promise<{ groups: SubGroup[]; nodes: string[] }>
  saveGroups: (id: string, groups: SubGroup[], renames?: Record<string, string>) => Promise<unknown>
}

export function subConfigApi(realm: 'admin' | 'user'): SubConfigApi {
  const api = realm === 'admin' ? adminApi : userApi
  const p = (id: string, what: string) => `/subscriptions/${encodeURIComponent(id)}/${what}`
  return {
    config: (id) => api.get<{ content: string; own: boolean }>(p(id, 'config')),
    saveConfig: (id, content) => api.put(p(id, 'config'), { content }),
    resetConfig: (id) => api.del(p(id, 'config')),
    groups: (id) => api.get<{ groups: SubGroup[]; nodes: string[] }>(p(id, 'groups')),
    saveGroups: (id, groups, renames) => api.put(p(id, 'groups'), { groups, renames: renames ?? {} }),
  }
}
