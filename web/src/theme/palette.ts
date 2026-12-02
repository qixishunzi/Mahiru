// Single source of truth for Mahiru colours. CSS variables (used by Tailwind
// utilities), Naive UI theme overrides and chart colours are all derived from
// these palettes. Dark mode is a selected palette, not an automatic inversion.

export type ThemeMode = 'light' | 'dark'

export interface Palette {
  bg: string
  surface: string
  surface2: string
  surface3: string
  border: string
  borderStrong: string
  text: string
  text2: string
  text3: string
  brand: string
  brandHover: string
  brandPressed: string
  brandSoft: string
  brandSofter: string
  brandInk: string
  onBrand: string
  success: string
  successSoft: string
  warning: string
  warningSoft: string
  danger: string
  dangerSoft: string
  info: string
  infoSoft: string
  /** Categorical chart series, fixed order (validated with the dataviz checks). */
  series: [string, string, string, string]
  grid: string
}

export const palettes: Record<ThemeMode, Palette> = {
  light: {
    bg: '#f8f6f1',
    surface: '#fffefb',
    surface2: '#f4f1ea',
    surface3: '#ece7dc',
    border: '#e7e1d5',
    borderStrong: '#d6cebf',
    text: '#29272a',
    text2: '#5c5852',
    text3: '#8d877d',
    brand: '#9a7a33',
    brandHover: '#ad8c42',
    brandPressed: '#836627',
    brandSoft: '#f3ead6',
    brandSofter: '#faf5ea',
    brandInk: '#7a5f22',
    onBrand: '#fffdf7',
    success: '#2f7d55',
    successSoft: '#e3f1e8',
    warning: '#b46a1f',
    warningSoft: '#f8ecdc',
    danger: '#bd3b34',
    dangerSoft: '#f8e3e1',
    info: '#3d6ea8',
    infoSoft: '#e4ecf6',
    series: ['#2a78d6', '#b07d1f', '#6250d6', '#1baf7a'],
    grid: '#eeeae1',
  },
  dark: {
    bg: '#151412',
    surface: '#1c1b18',
    surface2: '#23211d',
    surface3: '#2c2a25',
    border: '#2f2c27',
    borderStrong: '#3e3a33',
    text: '#ece8e0',
    text2: '#b4aea3',
    text3: '#837d72',
    brand: '#d2b06a',
    brandHover: '#dcbe80',
    brandPressed: '#b9964f',
    brandSoft: '#2f2919',
    brandSofter: '#24201a',
    brandInk: '#e2c78c',
    onBrand: '#1c1913',
    success: '#5fb282',
    successSoft: '#1d2b22',
    warning: '#db9a4c',
    warningSoft: '#2f2416',
    danger: '#e36b61',
    dangerSoft: '#341e1c',
    info: '#7ea3d6',
    infoSoft: '#1d2532',
    series: ['#3987e5', '#c98500', '#9085e9', '#199e70'],
    grid: '#2a2824',
  },
}

const CSS_VARS: [keyof Palette, string][] = [
  ['bg', '--m-bg'],
  ['surface', '--m-surface'],
  ['surface2', '--m-surface-2'],
  ['surface3', '--m-surface-3'],
  ['border', '--m-border'],
  ['borderStrong', '--m-border-strong'],
  ['text', '--m-text'],
  ['text2', '--m-text-2'],
  ['text3', '--m-text-3'],
  ['brand', '--m-brand'],
  ['brandHover', '--m-brand-hover'],
  ['brandSoft', '--m-brand-soft'],
  ['brandSofter', '--m-brand-softer'],
  ['brandInk', '--m-brand-ink'],
  ['onBrand', '--m-on-brand'],
  ['success', '--m-success'],
  ['successSoft', '--m-success-soft'],
  ['warning', '--m-warning'],
  ['warningSoft', '--m-warning-soft'],
  ['danger', '--m-danger'],
  ['dangerSoft', '--m-danger-soft'],
  ['info', '--m-info'],
  ['infoSoft', '--m-info-soft'],
  ['grid', '--m-grid'],
]

/** Writes the palette as CSS variables and toggles the `dark` class. */
export function applyPalette(mode: ThemeMode, root: HTMLElement = document.documentElement): void {
  const p = palettes[mode]
  for (const [key, name] of CSS_VARS) root.style.setProperty(name, p[key] as string)
  p.series.forEach((c, i) => root.style.setProperty(`--m-series-${i + 1}`, c))
  root.classList.toggle('dark', mode === 'dark')
  root.style.colorScheme = mode
}
