import { ref, watch, type Ref } from 'vue'

export type ViewMode = 'card' | 'list'

const PREFIX = 'mahiru.view.'

/** A card / list choice remembered per page in localStorage. */
export function useViewMode(key: string, fallback: ViewMode): Ref<ViewMode> {
  let saved: string | null = null
  try {
    saved = localStorage.getItem(PREFIX + key)
  } catch {
    // storage unavailable: start from the default
  }
  const mode = ref<ViewMode>(saved === 'card' || saved === 'list' ? saved : fallback)
  watch(mode, (m) => {
    try {
      localStorage.setItem(PREFIX + key, m)
    } catch {
      // storage unavailable: the choice lasts for this page only
    }
  })
  return mode
}
