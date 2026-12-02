import type { InjectionKey } from 'vue'

/**
 * Provided by HubView: pages rendered as a tab of a section skip their own
 * page title (the section title and tab bar above already name them).
 */
export const IN_HUB: InjectionKey<boolean> = Symbol('mahiru.in-hub')
