// Backup storage targets and their fields (备份设置, 从云端恢复).

export type BackupGroup = 's3' | 'r2' | 'webdav' | 'gdrive'

export const BACKUP_GROUPS: Record<BackupGroup, { title: string; keys: readonly string[]; required: readonly string[] }> = {
  s3: { title: 'S3', keys: ['endpoint', 'bucket', 'region', 'access_key', 'secret_key', 'prefix'], required: ['endpoint', 'bucket', 'access_key', 'secret_key'] },
  r2: { title: 'Cloudflare R2', keys: ['account_id', 'bucket', 'access_key', 'secret_key', 'prefix'], required: ['account_id', 'bucket', 'access_key', 'secret_key'] },
  webdav: { title: 'WebDAV', keys: ['url', 'username', 'password'], required: ['url'] },
  gdrive: { title: 'Google Drive', keys: ['client_id', 'client_secret', 'refresh_token', 'folder_id'], required: ['client_id', 'client_secret', 'refresh_token'] },
}
export const BACKUP_GROUP_NAMES = Object.keys(BACKUP_GROUPS) as BackupGroup[]
export const BACKUP_SECRET_KEYS = new Set(['secret_key', 'password', 'client_secret', 'refresh_token'])
export const BACKUP_MONO_KEYS = new Set(['endpoint', 'url', 'account_id', 'client_id', 'folder_id'])
export const isBackupGroup = (s: string): s is BackupGroup => s in BACKUP_GROUPS
