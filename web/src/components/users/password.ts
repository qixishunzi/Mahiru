// Strong random passwords that satisfy the backend policy
// (≥10 characters, 3 of lower/upper/digit/symbol). Ambiguous glyphs are avoided.

const LOWER = 'abcdefghijkmnpqrstuvwxyz'
const UPPER = 'ABCDEFGHJKLMNPQRSTUVWXYZ'
const DIGITS = '23456789'
const SYMBOLS = '-_.+=!*#%'

function pick(set: string, rnd: () => number): string {
  return set.charAt(Math.floor(rnd() * set.length))
}

function cryptoRandom(): number {
  const a = new Uint32Array(1)
  globalThis.crypto.getRandomValues(a)
  return a[0]! / 0x100000000
}

/** Generates a password containing every character class. */
export function generatePassword(length = 16, rnd: () => number = cryptoRandom): string {
  const n = Math.max(12, length)
  const all = LOWER + UPPER + DIGITS + SYMBOLS
  const chars = [pick(LOWER, rnd), pick(UPPER, rnd), pick(DIGITS, rnd), pick(SYMBOLS, rnd)]
  while (chars.length < n) chars.push(pick(all, rnd))
  // Fisher–Yates shuffle so the class order is not predictable
  for (let i = chars.length - 1; i > 0; i--) {
    const j = Math.floor(rnd() * (i + 1))
    ;[chars[i], chars[j]] = [chars[j]!, chars[i]!]
  }
  return chars.join('')
}
