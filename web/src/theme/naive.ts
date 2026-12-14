import type { GlobalThemeOverrides } from 'naive-ui'
import { palettes, type ThemeMode } from './palette'

const FONT =
  '"Mahiru Flags", ui-sans-serif, -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans CJK SC", "Helvetica Neue", Arial, sans-serif'
const MONO = '"Mahiru Flags", ui-monospace, "SF Mono", "Cascadia Mono", "JetBrains Mono", Menlo, Consolas, monospace'

export function naiveOverrides(mode: ThemeMode): GlobalThemeOverrides {
  const p = palettes[mode]
  return {
    common: {
      fontFamily: FONT,
      fontFamilyMono: MONO,
      fontSize: '14px',
      fontSizeMedium: '14px',
      fontWeightStrong: '600',
      borderRadius: '6px',
      borderRadiusSmall: '4px',
      primaryColor: p.brand,
      primaryColorHover: p.brandHover,
      primaryColorPressed: p.brandPressed,
      primaryColorSuppl: p.brandHover,
      successColor: p.success,
      successColorHover: p.success,
      successColorPressed: p.success,
      successColorSuppl: p.success,
      warningColor: p.warning,
      warningColorHover: p.warning,
      warningColorPressed: p.warning,
      warningColorSuppl: p.warning,
      errorColor: p.danger,
      errorColorHover: p.danger,
      errorColorPressed: p.danger,
      errorColorSuppl: p.danger,
      infoColor: p.info,
      infoColorHover: p.info,
      infoColorPressed: p.info,
      infoColorSuppl: p.info,
      textColorBase: p.text,
      textColor1: p.text,
      textColor2: p.text,
      textColor3: p.text2,
      placeholderColor: p.text3,
      bodyColor: p.bg,
      cardColor: p.surface,
      modalColor: p.surface,
      popoverColor: p.surface,
      tableColor: p.surface,
      tableHeaderColor: p.surface2,
      tableColorHover: p.brandSofter,
      tableColorStriped: p.surface2,
      inputColor: p.surface,
      borderColor: p.border,
      dividerColor: p.border,
      hoverColor: p.surface2,
      actionColor: p.surface2,
      closeIconColor: p.text3,
      boxShadow1: mode === 'light' ? '0 1px 2px rgba(41,39,42,0.05)' : '0 1px 2px rgba(0,0,0,0.4)',
      boxShadow2: mode === 'light' ? '0 4px 16px rgba(41,39,42,0.08)' : '0 4px 16px rgba(0,0,0,0.5)',
      boxShadow3: mode === 'light' ? '0 8px 28px rgba(41,39,42,0.10)' : '0 8px 28px rgba(0,0,0,0.55)',
    },
    Button: {
      textColorPrimary: p.onBrand,
      textColorHoverPrimary: p.onBrand,
      textColorPressedPrimary: p.onBrand,
      textColorFocusPrimary: p.onBrand,
      fontWeight: '500',
    },
    Card: {
      color: p.surface,
      colorModal: p.surface,
      colorPopover: p.surface,
      colorEmbedded: p.surface,
      borderColor: p.border,
      titleFontSizeSmall: '14px',
      titleFontSizeMedium: '15px',
      titleFontWeight: '600',
      paddingMedium: '16px 20px 20px',
    },
    Modal: {
      color: p.surface,
      textColor: p.text,
    },
    Dialog: {
      color: p.surface,
      textColor: p.text,
    },
    Popover: {
      color: p.surface,
      textColor: p.text,
    },
    DataTable: {
      thColor: p.surface2,
      thTextColor: p.text2,
      thFontWeight: '500',
      tdColor: p.surface,
      tdColorHover: p.brandSofter,
      borderColor: p.border,
      thPaddingSmall: '8px 10px',
      tdPaddingSmall: '8px 10px',
    },
    Menu: {
      itemTextColor: p.text2,
      itemIconColor: p.text3,
      itemTextColorHover: p.text,
      itemIconColorHover: p.text,
      itemColorHover: p.surface2,
      itemTextColorActive: p.text,
      itemIconColorActive: p.brand,
      itemColorActive: p.brandSoft,
      itemColorActiveHover: p.brandSoft,
      itemTextColorActiveHover: p.text,
      itemIconColorActiveHover: p.brand,
      itemColorActiveCollapsed: p.brandSoft,
      groupTextColor: p.text3,
      itemHeight: '36px',
      borderRadius: '6px',
      fontSize: '13.5px',
    },
    Layout: { color: p.bg, siderColor: p.surface, headerColor: p.surface, siderBorderColor: p.border, headerBorderColor: p.border },
    Tag: { borderRadius: '4px' },
    Tabs: { tabTextColorActiveLine: p.text, tabTextColorHoverLine: p.text, barColor: p.brand },
    Drawer: { color: p.surface },
    // dark: Naive's dark inputs have no border, so a field on a card would be invisible
    Input:
      mode === 'dark'
        ? { color: p.surface2, colorFocus: p.surface2, colorDisabled: p.surface, border: `1px solid ${p.borderStrong}` }
        : { color: p.surface, colorFocus: p.surface },
    ...(mode === 'dark'
      ? {
          InternalSelection: { color: p.surface2, colorActive: p.surface2, border: `1px solid ${p.borderStrong}` },
          DatePicker: { panelColor: p.surface },
        }
      : {}),
    // compact forms: the empty error line under each field is a small gap, not a 24px blank
    Form: {
      feedbackHeightSmall: '10px',
      feedbackHeightMedium: '12px',
      feedbackHeightLarge: '14px',
      labelHeightMedium: '22px',
      labelPaddingVertical: '0 0 4px 2px',
    },
  }
}
