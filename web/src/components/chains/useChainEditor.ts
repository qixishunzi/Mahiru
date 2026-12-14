import { computed, getCurrentScope, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { i18n } from '@/i18n'
import { chainApi, type ChainStatusLive } from '@/api/chains'
import { resourceApi } from '@/api/resources'
import type { ChainGraph, ChainIssue, Deployment, ForwardChain, Server } from '@/api/types'
import { History, emptyGraph, normalizeGraph, validateGraphLocally } from '@/utils/chainGraph'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import { useEventStream } from '@/composables/useEventStream'
import {
  canonical,
  clearDraft,
  indexIssues,
  mergeIssues,
  readDraft,
  sameGraph,
  writeDraft,
  type ChainDraft,
  type ChainMetaForm,
} from './chainModel'

const t = (k: string, v?: Record<string, unknown>) => (v ? i18n.global.t(k, v) : i18n.global.t(k))

function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage
  } catch {
    return null
  }
}

// The backend rejects graph updates while a chain is in one of these states.
const ACTIVE_DEPLOY = new Set(['deploying', 'rolling_back'])

/**
 * State of the topology editor for one chain: the working graph with
 * undo/redo, save/validate/deploy, local drafts, versions and live status.
 */
export function useChainEditor(chainId: () => string) {
  const chain = shallowRef<ForwardChain | null>(null)
  const loading = ref(false)
  const loadError = shallowRef<unknown>(null)

  const graph = shallowRef<ChainGraph>(emptyGraph())
  const savedGraph = shallowRef<ChainGraph>(emptyGraph())
  const meta = ref<ChainMetaForm>({ name: '', entry_domain: '', remark: '' })
  const savedMeta = ref<ChainMetaForm>({ name: '', entry_domain: '', remark: '' })

  let history = new History<ChainGraph>(emptyGraph())
  const canUndo = ref(false)
  const canRedo = ref(false)

  const serverIssues = shallowRef<ChainIssue[]>([])
  const validatedAt = ref<string | null>(null)
  const validating = ref(false)
  const saving = ref(false)
  const deploying = ref(false)

  const draft = shallowRef<ChainDraft | null>(null)
  const status = shallowRef<ChainStatusLive | null>(null)
  const statusError = shallowRef<unknown>(null)
  const deployment = shallowRef<Deployment | null>(null)
  const liveOn = ref(false)
  const serversById = shallowRef<Map<string, Server>>(new Map())

  const localIssues = computed(() =>
    validateGraphLocally(graph.value, {
      servers: serversById.value.size ? serversById.value : undefined,
      entryDomain: meta.value.entry_domain,
    }),
  )
  const issues = computed(() => mergeIssues(serverIssues.value, localIssues.value))
  const issueIndex = computed(() => indexIssues(issues.value))
  const serverStale = computed(() => validatedAt.value !== null && validatedAt.value !== canonical(graph.value))
  const graphDirty = computed(() => !sameGraph(graph.value, savedGraph.value))
  const metaDirty = computed(() => JSON.stringify(meta.value) !== JSON.stringify(savedMeta.value))
  const dirty = computed(() => graphDirty.value || metaDirty.value)
  const deployActive = computed(() => ACTIVE_DEPLOY.has(chain.value?.status ?? '') || ACTIVE_DEPLOY.has(deployment.value?.status ?? ''))

  function syncFlags() {
    canUndo.value = history.canUndo
    canRedo.value = history.canRedo
  }

  /** Applies an edit; edits sharing `coalesce` within a short window merge into one undo step. */
  function commit(next: ChainGraph, coalesce?: string) {
    graph.value = next
    history.push(next, coalesce)
    syncFlags()
  }

  function undo() {
    const g = history.undo()
    if (g) graph.value = g
    syncFlags()
  }

  function redo() {
    const g = history.redo()
    if (g) graph.value = g
    syncFlags()
  }

  function metaOf(c: ForwardChain): ChainMetaForm {
    return { name: c.name ?? '', entry_domain: c.entry_domain ?? '', remark: c.remark ?? '' }
  }

  async function load() {
    const id = chainId()
    if (!id) return
    loading.value = true
    loadError.value = null
    try {
      const [c] = await Promise.all([
        chainApi.get(id),
        resourceApi
          .all<Server>('servers')
          .then((list) => {
            serversById.value = new Map(list.map((s) => [s.id, s]))
          })
          .catch(() => undefined),
      ])
      chain.value = c
      const g = normalizeGraph(c.graph)
      graph.value = g
      savedGraph.value = g
      history = new History<ChainGraph>(g)
      syncFlags()
      meta.value = metaOf(c)
      savedMeta.value = metaOf(c)
      serverIssues.value = []
      validatedAt.value = null
      const d = readDraft(storage(), id)
      if (d && !sameGraph(d.graph, g)) draft.value = d
      else {
        if (d) clearDraft(storage(), id)
        draft.value = null
      }
      if (c.deployment_id || c.deployed_version) void refreshStatus()
    } catch (e) {
      loadError.value = e
    } finally {
      loading.value = false
    }
  }

  /** Reloads chain metadata (status, versions) without touching the working graph. */
  async function refreshChain() {
    const id = chainId()
    if (!id) return
    try {
      const [c] = await Promise.all([
        chainApi.get(id),
        resourceApi
          .all<Server>('servers')
          .then((list) => {
            serversById.value = new Map(list.map((s) => [s.id, s]))
          })
          .catch(() => undefined),
      ])
      chain.value = c
      if (!graphDirty.value) {
        const g = normalizeGraph(c.graph)
        if (!sameGraph(g, savedGraph.value)) {
          savedGraph.value = g
          graph.value = g
          history.push(g)
          syncFlags()
        }
      } else {
        savedGraph.value = normalizeGraph(c.graph)
      }
      if (!metaDirty.value) {
        meta.value = metaOf(c)
        savedMeta.value = metaOf(c)
      }
    } catch {
      // keep the current state; the next explicit action reports errors
    }
  }

  function restoreDraft() {
    if (draft.value) commit(draft.value.graph)
    draft.value = null
  }

  function discardDraft() {
    clearDraft(storage(), chainId())
    draft.value = null
  }

  let draftTimer: ReturnType<typeof setTimeout> | null = null
  watch(graph, () => {
    if (draftTimer) clearTimeout(draftTimer)
    draftTimer = setTimeout(() => {
      const c = chain.value
      if (!c || draft.value) return
      if (graphDirty.value) writeDraft(storage(), c.id, { version: c.version, graph: graph.value, saved_at: new Date().toISOString() })
      else clearDraft(storage(), c.id)
    }, 600)
  })

  async function save(): Promise<boolean> {
    const c = chain.value
    if (!c) return false
    if (!meta.value.name.trim()) {
      feedback.warning(`${t('chain.list.name')}: ${t('common.required')}`)
      return false
    }
    const patch: Parameters<typeof chainApi.update>[1] = {}
    if (graphDirty.value) patch.graph = graph.value
    if (meta.value.name !== savedMeta.value.name) patch.name = meta.value.name.trim()
    if (meta.value.entry_domain !== savedMeta.value.entry_domain) patch.entry_domain = meta.value.entry_domain
    if (meta.value.remark !== savedMeta.value.remark) patch.remark = meta.value.remark
    if (!Object.keys(patch).length) return true
    saving.value = true
    try {
      const updated = await chainApi.update(c.id, patch)
      chain.value = updated
      const g = normalizeGraph(updated.graph)
      savedGraph.value = g
      graph.value = g
      history.push(g)
      syncFlags()
      meta.value = metaOf(updated)
      savedMeta.value = metaOf(updated)
      clearDraft(storage(), c.id)
      feedback.success(t('chain.editor.saved', { v: updated.version }))
      return true
    } catch (e) {
      reportError(e)
      return false
    } finally {
      saving.value = false
    }
  }

  /** Server validation runs against the saved graph, so pending edits are saved first. */
  async function validate(): Promise<boolean> {
    const c = chain.value
    if (!c) return false
    if (dirty.value && !(await save())) return false
    validating.value = true
    try {
      const res = await chainApi.validate(c.id)
      serverIssues.value = res.issues ?? []
      validatedAt.value = canonical(graph.value)
      const errors = serverIssues.value.filter((i) => i.level === 'error').length
      if (res.ok && !errors) feedback.success(t('chain.list.validateOk'))
      else feedback.warning(t('chain.list.validateIssues', { n: serverIssues.value.length }))
      void refreshChain()
      return res.ok
    } catch (e) {
      reportError(e)
      return false
    } finally {
      validating.value = false
    }
  }

  async function deploy(): Promise<Deployment | null> {
    const c = chain.value
    if (!c) return null
    if (dirty.value) {
      feedback.warning(t('chain.editor.saveFirst'))
      return null
    }
    const errCount = issues.value.filter((i) => i.level === 'error').length
    if (errCount > 0) {
      feedback.warning(t('chain.list.validateIssues', { n: errCount }))
      return null
    }
    const ok = await confirmDialog({
      title: t('chain.deploy.confirmTitle'),
      content: t('chain.list.deployConfirm', { name: c.name, v: c.version }),
      positiveText: t('chain.editor.deploy'),
    })
    if (!ok) return null
    deploying.value = true
    try {
      const dep = await chainApi.deploy(c.id)
      deployment.value = dep
      feedback.success(t('chain.list.deployStarted'))
      void refreshChain()
      void refreshStatus()
      return dep
    } catch (e) {
      reportError(e)
      return null
    } finally {
      deploying.value = false
    }
  }

  async function refreshStatus() {
    const id = chainId()
    if (!id) return
    try {
      const s = await chainApi.status(id)
      status.value = s
      statusError.value = null
      if (s.deployment) deployment.value = s.deployment
      if (chain.value && s.status && s.status !== chain.value.status) void refreshChain()
    } catch (e) {
      statusError.value = e
    }
  }

  async function restoreVersion(v: number): Promise<boolean> {
    const c = chain.value
    if (!c) return false
    const ok = await confirmDialog({ content: t('chain.versions.restoreConfirm', { v }) })
    if (!ok) return false
    try {
      const updated = await chainApi.restore(c.id, v)
      feedback.success(t('chain.versions.restored', { v: updated.version }))
      clearDraft(storage(), c.id)
      await load()
      return true
    } catch (e) {
      reportError(e)
      return false
    }
  }

  // Live status: poll while the overlay is on or a deployment is running.
  let poll: ReturnType<typeof setInterval> | null = null
  watch(
    () => liveOn.value || deployActive.value,
    (on) => {
      if (poll) clearInterval(poll)
      poll = null
      if (on) {
        void refreshStatus()
        poll = setInterval(() => {
          if (typeof document === 'undefined' || document.visibilityState === 'visible') void refreshStatus()
        }, 5000)
      }
    },
  )

  const stream = useEventStream(['deploy'], (ev) => {
    const d = ev.data as { chain_id?: string; ref_id?: string }
    const id = chainId()
    if (id && (d.chain_id === id || d.ref_id === id)) {
      void refreshStatus()
      void refreshChain()
    }
  })

  if (getCurrentScope()) {
    onScopeDispose(() => {
      if (poll) clearInterval(poll)
      if (draftTimer) clearTimeout(draftTimer)
    })
  }

  return {
    chain,
    loading,
    loadError,
    graph,
    savedGraph,
    meta,
    commit,
    undo,
    redo,
    canUndo,
    canRedo,
    issues,
    issueIndex,
    localIssues,
    serverIssues,
    serverStale,
    dirty,
    graphDirty,
    validating,
    saving,
    deploying,
    draft,
    restoreDraft,
    discardDraft,
    status,
    statusError,
    deployment,
    deployActive,
    liveOn,
    streamStatus: stream.status,
    load,
    save,
    validate,
    deploy,
    refreshStatus,
    restoreVersion,
  }
}

export type ChainEditor = ReturnType<typeof useChainEditor>
