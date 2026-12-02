import { i18n } from '@/i18n'
import { serverApi, updateApi } from '@/api/ops'
import { resourceApi } from '@/api/resources'
import type { Server } from '@/api/types'
import { confirmDialog, feedback, reportError } from '@/services/feedback'

const t = (k: string, v?: Record<string, unknown>) => (v ? i18n.global.t(k, v) : i18n.global.t(k))

type ServerLike = Pick<Server, 'id' | 'name'>

/**
 * Upgrades the agents (and the Xray built into them) of the given servers to
 * the panel's version, one server after another. Resolves true when queued.
 */
export async function upgradeAgents(servers: ServerLike[], version: string): Promise<boolean> {
  if (!servers.length) return false
  const content =
    servers.length === 1
      ? t('srv.upgradeAgentConfirm', { name: servers[0]!.name, version })
      : t('srv.upgradeAgentsConfirm', { n: servers.length, version })
  if (!(await confirmDialog({ content }))) return false
  try {
    await updateApi.upgradeAgents({ server_ids: servers.map((s) => s.id) })
    feedback.success(t('srv.upgradeAgentQueued'))
    return true
  } catch (e) {
    reportError(e)
    return false
  }
}

/** Rotates the agent credential after confirmation. Resolves true on success. */
export async function rotateServerCredential(s: ServerLike): Promise<boolean> {
  if (!(await confirmDialog({ content: t('srv.rotateConfirm', { name: s.name }) }))) return false
  try {
    await serverApi.rotateCredential(s.id)
    feedback.success(t('srv.rotated'))
    return true
  } catch (e) {
    reportError(e)
    return false
  }
}

export async function revokeServerCredential(s: ServerLike): Promise<boolean> {
  if (!(await confirmDialog({ content: t('srv.revokeConfirm', { name: s.name }), danger: true }))) return false
  try {
    await serverApi.revokeCredential(s.id)
    feedback.success(t('srv.revoked'))
    return true
  } catch (e) {
    reportError(e)
    return false
  }
}

/** Restarts the embedded Xray (drops every live proxy connection on the server). */
export async function restartXray(s: ServerLike): Promise<boolean> {
  if (!(await confirmDialog({ content: t('srv.restartXrayConfirm', { name: s.name }), danger: true }))) return false
  try {
    await serverApi.createTask(s.id, { kind: 'core.restart', params: {} })
    feedback.success(t('srv.restartXrayQueued'))
    return true
  } catch (e) {
    reportError(e)
    return false
  }
}

export async function resyncServer(s: ServerLike): Promise<boolean> {
  try {
    const r = await serverApi.resync(s.id)
    if (r && r.changed) feedback.success(t('srv.resynced', { rev: r.revision }))
    else feedback.success(t('srv.resyncedSame'))
    return true
  } catch (e) {
    reportError(e)
    return false
  }
}

export async function setServerMaintenance(s: ServerLike, on: boolean): Promise<Server | null> {
  try {
    const saved = await resourceApi.update<Server>('servers', s.id, { maintenance: on })
    feedback.success(t('srv.maintenanceChanged'))
    return saved
  } catch (e) {
    reportError(e)
    return null
  }
}
