import { ref, watch } from 'vue'

const KEY = 'mahiru.hideAddresses'

function load(): boolean {
  try {
    return localStorage.getItem(KEY) === '1'
  } catch {
    return false
  }
}

// one switch for every page that shows server addresses (shared state)
const hidden = ref(load())
watch(hidden, (v) => {
  try {
    localStorage.setItem(KEY, v ? '1' : '0')
  } catch {
    // storage unavailable: the choice lasts until the page reloads
  }
})

/** Whether server addresses are masked (for screenshots and screen sharing); remembered in localStorage. */
export function useHideAddresses() {
  return hidden
}

/**
 * A server address with its identifying part masked: IPv4 keeps the first
 * two octets ("203.0.*.*"), IPv6 the first group, a domain its last two labels.
 */
export function maskAddress(addr: string): string {
  if (!addr) return ''
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(addr)) return addr.split('.').slice(0, 2).join('.') + '.*.*'
  if (addr.includes(':')) return `${addr.split(':')[0]}:*`
  const labels = addr.split('.')
  return labels.length > 2 ? `*.${labels.slice(-2).join('.')}` : '*'
}
