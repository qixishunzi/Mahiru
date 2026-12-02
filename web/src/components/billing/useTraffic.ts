import { watch } from 'vue'
import { billingApi, type SeriesQuery } from '@/api/billing'
import type { TrafficPoint } from '@/api/types'
import { useAsync } from '@/composables/useAsync'

/**
 * Loads `/traffic/series` whenever the query changes. Returns an empty list
 * (without a request) while the query is null, e.g. no object selected.
 */
export function useTrafficSeries(query: () => SeriesQuery | null) {
  const state = useAsync<TrafficPoint[]>(
    (signal) => {
      const q = query()
      return q ? billingApi.trafficSeries(q, signal) : Promise.resolve([])
    },
    { immediate: false, initial: [] },
  )
  watch(
    () => JSON.stringify(query()),
    () => void state.run(),
    { immediate: true },
  )
  return state
}
