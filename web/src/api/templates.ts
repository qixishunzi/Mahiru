// Config file templates (internal/subscription/filetemplates.go): admin and
// user center endpoints.
import { adminApi, userApi } from './index'

export type FileFormat = 'clash' | 'singbox' | 'surge' | 'loon' | 'quanx'

/** GET …/formats: a template format and the clients that read it. */
export interface FileFormatInfo {
  format: FileFormat
  name: string
  ext: string
  clients: string[]
}

/** A rendered template with the nodes the viewer would get. */
export interface TemplatePreview {
  body: string
  filtered: { node: string; reason: string }[] | null
  warnings: string[] | null
  client: string
  nodes: number
}

export interface TemplatePreviewInput {
  format: string
  client?: string
  content: string
}

/** A template as users see it (GET /user/templates). */
export interface UserTemplate {
  id: string
  name: string
  format: FileFormat
  remark: string
  mine: boolean
  is_default: boolean
  updated_at: string
  content?: string
}

export interface UserTemplateList {
  templates: UserTemplate[] | null
  formats: FileFormatInfo[]
  max_own: number
}

export interface UserTemplateInput {
  name: string
  format: string
  content: string
}

export const templateApi = {
  formats: () => adminApi.get<FileFormatInfo[]>('/subscription-templates/formats'),
  preview: (input: TemplatePreviewInput & { user_id?: string }) =>
    adminApi.post<TemplatePreview>('/subscription-templates/preview', input),
  fetch: (url: string) =>
    adminApi.post<{ content: string; format: FileFormat | ''; url: string; name: string }>('/subscription-templates/fetch', { url }),
}

const seg = encodeURIComponent

export const ucTemplateApi = {
  list: (signal?: AbortSignal) => userApi.get<UserTemplateList>('/templates', undefined, { signal }),
  get: (id: string) => userApi.get<UserTemplate>(`/templates/${seg(id)}`),
  create: (input: UserTemplateInput) => userApi.post<UserTemplate>('/templates', input),
  update: (id: string, input: UserTemplateInput) => userApi.put<UserTemplate>(`/templates/${seg(id)}`, input),
  remove: (id: string) => userApi.del(`/templates/${seg(id)}`),
  preview: (input: TemplatePreviewInput) => userApi.post<TemplatePreview>('/templates/preview', input),
  choose: (subscriptionId: string, templateIds: Record<string, string>) =>
    userApi.put<{ template_ids: Record<string, string> }>(`/subscriptions/${seg(subscriptionId)}/templates`, { template_ids: templateIds }),
}

/** Starting points for a blank template. */
export const BLANK_TEMPLATES: Record<FileFormat, string> = {
  clash: `mixed-port: 7890
mode: rule
proxy-groups:
  - name: 节点选择
    type: select
    include-all: true
  - name: 自动选择
    type: url-test
    include-all: true
    url: https://www.gstatic.com/generate_204
    interval: 300
rules:
  - GEOIP,private,DIRECT,no-resolve
  - GEOIP,CN,DIRECT
  - MATCH,节点选择
`,
  singbox: `{
  "outbounds": [
    { "type": "selector", "tag": "节点选择", "outbounds": ["自动选择", "{all}"] },
    { "type": "urltest", "tag": "自动选择", "outbounds": ["{all}"] },
    { "type": "direct", "tag": "direct" }
  ],
  "route": { "final": "节点选择" }
}
`,
  surge: `[General]
loglevel = notify

[Proxy]

[Proxy Group]
节点选择 = select, include-all-proxies=1

[Rule]
GEOIP,CN,DIRECT
FINAL,节点选择
`,
  loon: `[General]

[Proxy]

[Remote Filter]
全部节点 = NameRegex, FilterKey = "."

[Proxy Group]
节点选择 = select,全部节点

[Rule]
GEOIP,CN,DIRECT
FINAL,节点选择
`,
  quanx: `[general]

[policy]
static=节点选择, server-tag-regex=.*

[server_local]

[filter_local]
geoip, cn, direct
final, 节点选择
`,
}

/** Guesses the format of pasted or uploaded text (same rules as the server). */
export function detectFormat(text: string): FileFormat | '' {
  const s = text.replace(/^﻿/, '').trim()
  if (!s) return ''
  if (s.startsWith('{')) return 'singbox'
  const low = s.toLowerCase()
  if (low.includes('[server_local]') || low.includes('[filter_remote]') || low.includes('[policy]')) return 'quanx'
  if (low.includes('[remote filter]') || low.includes('[remote proxy]') || low.includes('[proxy chain]')) return 'loon'
  if (low.includes('[proxy group]') || low.includes('[general]')) return 'surge'
  return 'clash'
}

/** Largest accepted template (format.MaxFileTemplate). */
export const MAX_TEMPLATE_BYTES = 512 * 1024
