import { getCurrentScope, onScopeDispose, ref, type Ref } from 'vue'

function media(query: string): Ref<boolean> {
  const r = ref(false)
  if (typeof window === 'undefined' || !window.matchMedia) return r
  const mq = window.matchMedia(query)
  r.value = mq.matches
  const on = (e: MediaQueryListEvent) => {
    r.value = e.matches
  }
  mq.addEventListener('change', on)
  if (getCurrentScope()) onScopeDispose(() => mq.removeEventListener('change', on))
  return r
}

/** Responsive flags: mobile < 768px, tablet < 1100px. */
export function useBreakpoint() {
  return {
    isMobile: media('(max-width: 767px)'),
    isTablet: media('(max-width: 1099px)'),
  }
}
