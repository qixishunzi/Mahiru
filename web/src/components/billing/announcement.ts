import type { Announcement } from '@/api/types'
import { parseDate } from '@/utils/format'

export type AnnouncementState = 'live' | 'scheduled' | 'expired' | 'hidden'

/** Display state of an announcement in the user center. */
export function announcementState(
  a: Pick<Announcement, 'visible' | 'published_at' | 'expires_at'>,
  now: number = Date.now(),
): AnnouncementState {
  if (!a.visible) return 'hidden'
  const exp = parseDate(a.expires_at)
  if (exp && exp.getTime() <= now) return 'expired'
  const pub = parseDate(a.published_at)
  if (pub && pub.getTime() > now) return 'scheduled'
  return 'live'
}

/** Resource whose objects an announcement audience refers to. */
export function audienceResource(audience: string | null | undefined): string | null {
  if (audience === 'plan') return 'plans'
  return null
}
