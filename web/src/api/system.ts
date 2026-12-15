// System administration endpoints: permissions catalog, administrators, API
// tokens, backups and settings (docs/API.md "运维").
import { adminApi } from './index'
import type {
  APITokenInput,
  BackupRecord,
  BackupSettings,
  IssuedAPIToken,
  Paged,
  PermissionCatalog,
  SiteSettings,
  TelegramBindCode,
  TelegramSettings,
} from './types'

/**
 * Result of `POST /backups/{id}/restore`. The contract does not fix the
 * shape; the page renders whatever object the server returns.
 */
export type RestoreResult = Record<string, unknown> | null

export interface BackupCreateInput {
  /** full | config (model.BackupRecord.kind) */
  kind: string
}

export const systemApi = {
  permissions(): Promise<PermissionCatalog> {
    return adminApi.get<PermissionCatalog>('/permissions')
  },

  resetAdminPassword(id: string, password: string): Promise<null> {
    return adminApi.post<null>(`/admins/${encodeURIComponent(id)}/reset-password`, { password })
  },

  issueToken(input: APITokenInput): Promise<IssuedAPIToken> {
    return adminApi.post<IssuedAPIToken>('/api-tokens', input)
  },
  revokeToken(id: string): Promise<null> {
    return adminApi.post<null>(`/api-tokens/${encodeURIComponent(id)}/revoke`, {})
  },
  rotateToken(id: string): Promise<IssuedAPIToken> {
    return adminApi.post<IssuedAPIToken>(`/api-tokens/${encodeURIComponent(id)}/rotate`, {})
  },

  backups(query: { page: number; page_size: number }, signal?: AbortSignal): Promise<Paged<BackupRecord>> {
    return adminApi.page<BackupRecord>('/backups', query, { signal })
  },
  createBackup(input: BackupCreateInput): Promise<BackupRecord | null> {
    return adminApi.post<BackupRecord | null>('/backups', input)
  },
  restoreBackup(id: string, dryRun: boolean, passphrase = ''): Promise<RestoreResult> {
    return adminApi.post<RestoreResult>(`/backups/${encodeURIComponent(id)}/restore`, { dry_run: dryRun, passphrase })
  },
  /** Backups on the configured cloud targets (从云端导入). */
  remoteBackups(): Promise<RemoteBackupSource[]> {
    return adminApi.get<RemoteBackupSource[]>('/backups/remote')
  },
  importRemoteBackup(target: string, name: string): Promise<BackupRecord> {
    return adminApi.post<BackupRecord>('/backups/remote/import', { target, name })
  },
  /** A backup file downloaded earlier, added to the list to be restored. */
  uploadBackup(file: File): Promise<BackupRecord> {
    const fd = new FormData()
    fd.append('file', file)
    return adminApi.post<BackupRecord>('/backups/upload', fd)
  },
  /** Raw response for the file download. */
  downloadBackup(id: string): Promise<Response> {
    return adminApi.raw('GET', `/backups/${encodeURIComponent(id)}/download`, {
      headers: { Accept: 'application/octet-stream, application/json' },
    })
  },
  deleteBackup(id: string, remote = false): Promise<null> {
    return adminApi.del(`/backups/${encodeURIComponent(id)}${remote ? '?remote=1' : ''}`)
  },

  /** 隐藏面板地址检查 (internal/hostguard): sends DNS / HTTPS requests out, so only on demand. */
  /** GET /system/client-ip: how the panel sees this request (真实 IP). */
  clientIp(): Promise<ClientIpInfo> {
    return adminApi.get<ClientIpInfo>('/system/client-ip')
  },
  hidePanelCheck(): Promise<{ items: { key: string; ok: boolean; warning?: boolean; detail?: string }[] }> {
    return adminApi.post('/settings/hide-panel/check', {})
  },
  /** 面板图标: upload (PNG / JPEG / GIF / WebP, at most 1 MB) or back to the built-in one. */
  uploadIcon(file: File): Promise<{ icon_version: number }> {
    const fd = new FormData()
    fd.append('file', file)
    return adminApi.post('/settings/branding/icon', fd)
  },
  /** 面板图标 from an image link: the panel downloads and keeps its own copy. */
  iconFromUrl(url: string): Promise<{ icon_version: number }> {
    return adminApi.post('/settings/branding/icon-url', { url })
  },
  resetIcon(): Promise<{ icon_version: number }> {
    return adminApi.del('/settings/branding/icon')
  },
  /** Administrator avatar: upload (PNG / JPEG / GIF / WebP, at most 1 MB), fetch from URL, or reset. */
  uploadAvatar(file: File): Promise<{ avatar_version: number }> {
    const fd = new FormData()
    fd.append('file', file)
    return adminApi.post('/auth/avatar', fd)
  },
  avatarFromUrl(url: string): Promise<{ avatar_version: number }> {
    return adminApi.post('/auth/avatar-url', { url })
  },
  resetAvatar(): Promise<{ avatar_version: number }> {
    return adminApi.del('/auth/avatar')
  },
  site(signal?: AbortSignal): Promise<SiteSettings> {
    return adminApi.get<SiteSettings>('/settings', undefined, { signal })
  },
  saveSite(v: SiteSettings): Promise<SiteSettings> {
    return adminApi.put<SiteSettings>('/settings', v)
  },
  telegram(signal?: AbortSignal): Promise<TelegramSettings> {
    return adminApi.get<TelegramSettings>('/settings/telegram', undefined, { signal })
  },
  saveTelegram(v: TelegramSettings): Promise<TelegramSettings | null> {
    return adminApi.put<TelegramSettings | null>('/settings/telegram', v)
  },
  /** Issues a one-time Telegram bind code for the signed-in administrator. */
  telegramBindCode(): Promise<TelegramBindCode> {
    return adminApi.post<TelegramBindCode>('/telegram/bind-code', {})
  },
  backupSettings(signal?: AbortSignal): Promise<BackupSettings> {
    return adminApi.get<BackupSettings>('/settings/backup', undefined, { signal })
  },
  /** Uploads and deletes a probe file on the remote target (write + delete permission). */
  testBackupTarget(v: BackupSettings): Promise<{
    ok: boolean
    step?: string
    error?: string
    results?: { target: string; ok: boolean; step?: string; error?: string }[]
  }> {
    return adminApi.post('/settings/backup/test', v)
  },
  saveBackupSettings(v: BackupSettings): Promise<BackupSettings | null> {
    return adminApi.put<BackupSettings | null>('/settings/backup', v)
  },
}

/** Value the API uses for "secret is set" (pkg/secret.Masked). */
export const MASKED = '******'

/**
 * Secret string inputs: the form shows an empty box for a stored secret.
 * Leaving it empty keeps the stored value (the masked marker is sent back);
 * typing replaces it.
 */
export function secretForSave(input: string, original: string | null | undefined): string {
  if (input !== '' && input !== MASKED) return input
  return original ? MASKED : ''
}

/** POST /agent-address/check (internal/agentaddr). */
export interface AgentAddressCheck {
  url: string
  host: string
  ips: string[]
  reaches_panel: boolean
  error?: string
  panel_port: string
}

/** One server in a switch of the agent address. */
export interface AgentSwitchResult {
  server_id: string
  name: string
  result: 'switched' | 'already' | 'kept' | 'pending' | 'failed'
  message?: string
}

/** GET /agent-address/status — the running or last switch. */
export interface AgentSwitchRun {
  url: string
  started_at: string
  finished_at: string | null
  results: AgentSwitchResult[]
  saved: boolean
  error?: string
}

/** Changing the agent address in three checked steps. */
/** A backup archive on a cloud target. */
export interface RemoteBackupFile {
  name: string
  size: number
  modified: string
}

export interface RemoteBackupSource {
  target: string
  files: RemoteBackupFile[]
  error?: string
}

export const panelProxyApi = {
  get: () => adminApi.get<{ public_url: string; target: string }>('/panel-proxy'),
  apply: (url: string) => adminApi.post<{ public_url: string }>('/panel-proxy', { url }),
}

export const agentAddressApi = {
  check: (url: string) => adminApi.post<AgentAddressCheck>('/agent-address/check', { url }),
  test: (url: string, serverId: string) =>
    adminApi.post<{ ok: boolean; result: AgentSwitchResult }>('/agent-address/test', { url, server_id: serverId }),
  /** "" switches back to the panel's own address. */
  apply: (url: string) => adminApi.post<AgentSwitchRun>('/agent-address/apply', { url }),
  status: () => adminApi.get<AgentSwitchRun | null>('/agent-address/status'),
}

/** GET /system/client-ip. */
export interface ClientIpInfo {
  ip: string
  peer: string
  edge: string
  via_cdn: boolean
  https: boolean
  headers: Record<string, string>
  /** the mode the forwarding headers point to ("" when none) */
  detected: string
  mode: string
}
