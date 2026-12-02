// App icons of the subscription clients (from each app's App Store listing or
// project repository), shown next to the clients in the copy and import menus.
import clashVerge from '@/assets/clients/clash-verge.png'
import loon from '@/assets/clients/loon.png'
import mihomo from '@/assets/clients/mihomo.png'
import quanx from '@/assets/clients/quanx.png'
import shadowrocket from '@/assets/clients/shadowrocket.png'
import singbox from '@/assets/clients/singbox.png'
import stash from '@/assets/clients/stash.png'
import surge from '@/assets/clients/surge.png'
import v2rayn from '@/assets/clients/v2rayn.png'
import v2rayng from '@/assets/clients/v2rayng.png'

const ICONS: Record<string, string> = {
  mihomo,
  clash: mihomo,
  'clash-verge': clashVerge,
  stash,
  singbox,
  surge,
  loon,
  quanx,
  shadowrocket,
  v2rayn,
  v2rayng,
}

/** The app icon of a client ("" for plain node lists). */
export function clientIcon(id: string): string {
  return ICONS[id] ?? ''
}
