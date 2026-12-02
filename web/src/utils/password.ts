/**
 * Mirrors the backend password policy (auth.ValidatePasswordPolicy):
 * at least 10 characters and at least 3 of lowercase, uppercase, digit, symbol.
 */
export function passwordClasses(pw: string): number {
  let n = 0
  if (/[a-z]/.test(pw)) n++
  if (/[A-Z]/.test(pw)) n++
  if (/\d/.test(pw)) n++
  if (/[^A-Za-z0-9]/.test(pw)) n++
  return n
}

export function meetsPasswordPolicy(pw: string): boolean {
  return [...pw].length >= 10 && passwordClasses(pw) >= 3
}

/** 0–4 strength score for a meter. */
export function passwordScore(pw: string): number {
  if (!pw) return 0
  let s = Math.min(passwordClasses(pw), 4)
  if ([...pw].length < 10) s = Math.min(s, 1)
  if ([...pw].length >= 16 && s >= 3) s = 4
  return s
}
