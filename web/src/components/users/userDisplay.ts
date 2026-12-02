// Small display helpers shared by the user card and the users table.

type Translate = (key: string, values?: Record<string, unknown>) => string

/** "13 天后到期" / "今天到期" / "已过期 2 天", toned by urgency (days from daysUntil). */
export function expiryText(days: number | null, t: Translate): { text: string; tone: string } {
  if (days === null) return { text: t('usr.card.noExpiry'), tone: 'text-ink-3' }
  if (days < 0) return { text: t('usr.card.expiredAgo', { n: -days }), tone: 'text-bad' }
  if (days === 0) return { text: t('usr.card.expiresToday'), tone: 'text-bad' }
  return { text: t('usr.card.expiresIn', { n: days }), tone: days <= 7 ? 'text-warn' : 'text-ink-3' }
}
