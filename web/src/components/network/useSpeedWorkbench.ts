import { reactive } from 'vue'
import { adminApi } from '@/api'
import { speedtestApi } from '@/api/ops'
import type { SpeedtestResult } from '@/api/types'
import { errorMessage } from '@/utils/labels'

// 节点测速 workbench state. Module level, so closing (or collapsing) the
// workbench keeps runs going and results visible; the node list reads the
// running state from here too.

export type SpeedMode = 'latency' | 'speed'
/** "panel" is the panel itself; anything else is a server id. */
export type SpeedSource = string
export const PANEL_SOURCE = 'panel'

export interface Measure {
  state: 'idle' | 'running' | 'done' | 'error'
  result: SpeedtestResult | null
  /** Request error (the run could not be started). */
  error: string
}

export interface NodeMeasures {
  latency: Measure
  speed: Measure
}

const SOURCE_KEY = 'mahiru.speed-source'
const THREADS_KEY = 'mahiru.speed-threads'

function readLocal(key: string): string {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}
function writeLocal(key: string, v: string) {
  try {
    localStorage.setItem(key, v)
  } catch {
    // remembered for this session only
  }
}

export const workbench = reactive({
  show: false,
  /** Collapsed to the floating button (outside click / Esc); × closes for real. */
  collapsed: false,
  /** Nodes checked when the workbench opens (row action / drawer). */
  preselect: [] as string[],
  source: readLocal(SOURCE_KEY) || PANEL_SOURCE,
  threads: readLocal(THREADS_KEY) === '8' ? 8 : 1,
  nodes: {} as Record<string, NodeMeasures>,
  /** Latest stored results were loaded once. */
  loaded: false,
})

export function openWorkbench(nodeIds: string[] = []) {
  workbench.preselect = nodeIds
  workbench.show = true
  workbench.collapsed = false
}

export function rememberChoice() {
  writeLocal(SOURCE_KEY, workbench.source)
  writeLocal(THREADS_KEY, String(workbench.threads))
}

function measures(id: string): NodeMeasures {
  let m = workbench.nodes[id]
  if (!m) {
    m = { latency: { state: 'idle', result: null, error: '' }, speed: { state: 'idle', result: null, error: '' } }
    workbench.nodes[id] = m
  }
  return m
}

export function isRunning(id: string): boolean {
  const m = workbench.nodes[id]
  return !!m && (m.latency.state === 'running' || m.speed.state === 'running')
}

export function anyRunning(): boolean {
  return Object.keys(workbench.nodes).some(isRunning)
}

/** A speed result carries a download; a latency result does not. */
export function isSpeedResult(r: SpeedtestResult): boolean {
  return r.detail?.mode === 'speed' || r.down_bps > 0 || r.detail?.threads !== undefined
}

const ACCEPTED_NODE_KINDS = new Set(['proxy', 'real_ping', 'tcp_ping'])

/** The latest stored node test of every node (from any source). */
export async function loadLatest(force = false) {
  if (workbench.loaded && !force) return
  const page = await adminApi.page<SpeedtestResult>('/speedtest-results', { target_kind: 'node', page_size: 500 })
  for (const r of page.items) {
    if (!ACCEPTED_NODE_KINDS.has(r.kind)) continue
    const m = measures(r.target_id)
    const slot = isSpeedResult(r) ? m.speed : m.latency
    if (slot.state === 'idle' && !slot.result) slot.result = r
    // a speed test measures the latency too
    if (isSpeedResult(r) && m.latency.state === 'idle' && !m.latency.result && r.ok) m.latency.result = r
  }
  workbench.loaded = true
}

export function clearResults() {
  for (const [id, m] of Object.entries(workbench.nodes)) {
    if (isRunning(id)) continue
    m.latency = { state: 'idle', result: null, error: '' }
    m.speed = { state: 'idle', result: null, error: '' }
  }
}

const POLL_MS = 1500
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

/** Runs one test kind on the given nodes from the chosen source; results fill in as they arrive. */
export async function runTests(nodeIds: string[], mode: SpeedMode) {
  const ids = nodeIds.filter((id) => !workbench.nodes[id] || workbench.nodes[id]![mode].state !== 'running')
  if (!ids.length) return
  for (const id of ids) {
    const m = measures(id)
    m[mode] = { state: 'running', result: m[mode].result, error: '' }
  }
  const params: Record<string, unknown> = { mode }
  if (mode === 'speed') params.threads = workbench.threads
  try {
    const task = await speedtestApi.run({
      kind: 'proxy',
      targets: ids.map((id) => ({ kind: 'node', id })),
      server_ids: [workbench.source],
      params,
    })
    // one source runs its tests one after another: give the last one time
    const until = Date.now() + (mode === 'speed' ? 60_000 + 25_000 * ids.length : 60_000 + 10_000 * ids.length)
    const pending = new Set(ids)
    while (pending.size && Date.now() < until) {
      await sleep(POLL_MS)
      let items: SpeedtestResult[]
      try {
        items = (await speedtestApi.results({ task_id: task.id, page_size: 500 })).items
      } catch {
        continue // a missed poll is retried
      }
      for (const r of items) {
        if (!pending.has(r.target_id)) continue
        pending.delete(r.target_id)
        const m = measures(r.target_id)
        m[mode] = { state: r.ok ? 'done' : 'error', result: r, error: '' }
        if (mode === 'speed' && r.ok && r.latency_ms > 0) m.latency = { state: 'done', result: r, error: '' }
      }
    }
    for (const id of pending) {
      const m = measures(id)
      m[mode] = { state: 'error', result: m[mode].result, error: 'timeout' }
    }
  } catch (e) {
    for (const id of ids) {
      const m = measures(id)
      if (m[mode].state === 'running') m[mode] = { state: 'error', result: m[mode].result, error: errorMessage(e) }
    }
  }
}
