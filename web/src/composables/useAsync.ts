import { getCurrentScope, onScopeDispose, ref, shallowRef, type Ref, type ShallowRef } from 'vue'

export interface AsyncState<T> {
  data: ShallowRef<T | undefined>
  error: ShallowRef<unknown>
  loading: Ref<boolean>
  /** Runs the loader; concurrent runs abort the previous one. */
  run: () => Promise<T | undefined>
  /** Same as run but keeps the previous data visible while loading. */
  reload: () => Promise<T | undefined>
  abort: () => void
}

/**
 * Wraps an async loader with loading/error state and abort-on-rerun. The
 * loader receives an AbortSignal that it should pass to the API client.
 */
export function useAsync<T>(
  loader: (signal: AbortSignal) => Promise<T>,
  opts: { immediate?: boolean; initial?: T; keepData?: boolean } = {},
): AsyncState<T> {
  const data = shallowRef<T | undefined>(opts.initial)
  const error = shallowRef<unknown>(null)
  const loading = ref(false)
  let controller: AbortController | null = null

  async function exec(clear: boolean): Promise<T | undefined> {
    controller?.abort()
    const c = new AbortController()
    controller = c
    loading.value = true
    error.value = null
    if (clear && !opts.keepData) data.value = opts.initial
    try {
      const v = await loader(c.signal)
      if (controller === c) data.value = v
      return v
    } catch (e) {
      if (e instanceof DOMException && e.name === 'AbortError') return undefined
      if (controller === c) error.value = e
      return undefined
    } finally {
      if (controller === c) {
        loading.value = false
        controller = null
      }
    }
  }

  const abort = () => {
    controller?.abort()
    controller = null
    loading.value = false
  }

  if (getCurrentScope()) onScopeDispose(abort)
  if (opts.immediate !== false) void exec(true)

  return { data, error, loading, run: () => exec(true), reload: () => exec(false), abort }
}

/** Polls `fn` every `ms` while the scope is alive and the document is visible. */
export function usePolling(fn: () => unknown, ms: number, enabled: Ref<boolean> = ref(true)): { stop: () => void } {
  let timer: ReturnType<typeof setInterval> | null = setInterval(() => {
    if (enabled.value && (typeof document === 'undefined' || document.visibilityState === 'visible')) fn()
  }, ms)
  const stop = () => {
    if (timer) clearInterval(timer)
    timer = null
  }
  if (getCurrentScope()) onScopeDispose(stop)
  return { stop }
}
