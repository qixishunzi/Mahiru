import type { Component } from 'vue'
import { ArrowLeftRight, Boxes, LayoutDashboard, Megaphone, Package, Radar, Rss, ScrollText, Server, Settings, ShieldCheck, Users } from '@lucide/vue'
import { hasAny, type PermissionList } from '@/utils/permission'

// Admin information architecture: eleven sidebar sections, each a page or a set
// of tabs. A tab is a named route; labels are `nav.sections.<key>` and
// `nav.tabs.<key>`. Detail views open in centered dialogs on the section
// page, so the sidebar never lists individual objects.

export interface NavTab {
  key: string
  /** Route name. */
  route: string
  /** Permission required to see the tab (any of). */
  perms: string[]
}

export interface NavSection {
  key: string
  icon: Component
  /** The first permitted tab is the section's landing page. */
  tabs: NavTab[]
}

export const adminNav: NavSection[] = [
  {
    key: 'overview',
    icon: LayoutDashboard,
    tabs: [
      { key: 'dashboard', route: 'dashboard', perms: ['dashboard:read'] },
      { key: 'traffic', route: 'traffic', perms: ['traffic:read'] },
      { key: 'topology', route: 'topology', perms: ['dashboard:read'] },
      { key: 'events', route: 'events', perms: ['alerts:read'] },
    ],
  },
  { key: 'servers', icon: Server, tabs: [{ key: 'servers', route: 'servers', perms: ['servers:read'] }] },
  {
    key: 'nodes',
    icon: Boxes,
    tabs: [
      { key: 'nodes', route: 'nodes', perms: ['nodes:read'] },
      { key: 'nodeGroups', route: 'node-groups', perms: ['node_groups:read'] },
      { key: 'outbounds', route: 'outbounds', perms: ['outbounds:read'] },
      { key: 'external', route: 'external', perms: ['external:read'] },
      { key: 'ipResources', route: 'ip-resources', perms: ['servers:read'] },
      { key: 'speedtests', route: 'speedtests', perms: ['speedtests:read'] },
    ],
  },
  {
    key: 'forward',
    icon: ArrowLeftRight,
    tabs: [
      { key: 'forwardChains', route: 'forward-chains', perms: ['chains:read'] },
      { key: 'privateLinks', route: 'private-links', perms: ['private_links:read', 'wireguard:read'] },
      { key: 'proxyChains', route: 'proxy-chains', perms: ['chains:read', 'outbounds:read'] },
      { key: 'loadBalance', route: 'lb-policies', perms: ['lb_policies:read'] },
    ],
  },
  {
    key: 'users',
    icon: Users,
    tabs: [
      { key: 'users', route: 'users', perms: ['users:read'] },
      { key: 'userExits', route: 'user-exits', perms: ['user_exits:read'] },
    ],
  },
  { key: 'traffic-monitor', icon: Radar, tabs: [{ key: 'trafficMonitor', route: 'traffic-monitor', perms: ['traffic:monitor'] }] },
  { key: 'plans', icon: Package, tabs: [{ key: 'plans', route: 'plans', perms: ['plans:read'] }] },
  {
    key: 'subscriptions',
    icon: Rss,
    tabs: [
      { key: 'subscriptions', route: 'subscriptions', perms: ['subscriptions:read'] },
      { key: 'subTemplates', route: 'subscription-templates', perms: ['sub_templates:read'] },
    ],
  },
  { key: 'announcements', icon: Megaphone, tabs: [{ key: 'announcements', route: 'announcements', perms: ['announcements:read'] }] },
  {
    key: 'certificates',
    icon: ShieldCheck,
    tabs: [
      { key: 'certificates', route: 'certificates', perms: ['certificates:read'] },
      { key: 'domains', route: 'domains', perms: ['domains:read'] },
      { key: 'dnsProviders', route: 'dns-providers', perms: ['dns:read'] },
      { key: 'nginx', route: 'nginx', perms: ['nginx:read'] },
    ],
  },
  { key: 'logs', icon: ScrollText, tabs: [{ key: 'logs', route: 'logs', perms: ['logs:read', 'audit:read'] }] },
  {
    key: 'system',
    icon: Settings,
    tabs: [
      { key: 'settings', route: 'settings', perms: ['settings:read'] },
      { key: 'panelUpdate', route: 'panel-update', perms: ['updates:read'] },
      { key: 'admins', route: 'admins', perms: ['admins:read', 'roles:read'] },
      { key: 'apiTokens', route: 'api-tokens', perms: ['api_tokens:read'] },
      { key: 'alerts', route: 'alerts', perms: ['alerts:read', 'notifications:read'] },
      { key: 'backups', route: 'backups', perms: ['backups:read'] },
      { key: 'tasks', route: 'tasks', perms: ['tasks:read'] },
      { key: 'ruleSets', route: 'rule-sets', perms: ['rule_sets:read'] },
    ],
  },
]

/** Full pages that belong to a section without being one of its tabs. */
export const SECTION_PAGES: Record<string, string> = {
  'chain-editor': 'forward',
  'forward-rules': 'forward',
  'sub-template-editor': 'subscriptions',
}

export function findSection(key: string | null | undefined): NavSection | null {
  return adminNav.find((s) => s.key === key) ?? null
}

/** The section and tab a route name belongs to. */
export function locateRoute(route: string | null | undefined): { section: NavSection; tab: NavTab | null } | null {
  if (!route) return null
  for (const section of adminNav) {
    const tab = section.tabs.find((x) => x.route === route)
    if (tab) return { section, tab }
  }
  const owner = findSection(SECTION_PAGES[route])
  return owner ? { section: owner, tab: null } : null
}

/** Tabs of a section the admin may open. */
export function permittedTabs(section: NavSection, perms: PermissionList): NavTab[] {
  return section.tabs.filter((x) => hasAny(perms, x.perms))
}

/** Sidebar entries: sections with at least one permitted tab, linking to the first of them. */
export function visibleSections(perms: PermissionList): { section: NavSection; route: string; tabs: NavTab[] }[] {
  const out: { section: NavSection; route: string; tabs: NavTab[] }[] = []
  for (const section of adminNav) {
    const tabs = permittedTabs(section, perms)
    if (tabs.length) out.push({ section, route: tabs[0]!.route, tabs })
  }
  return out
}

/** Every route name a tab points to (used to validate redirects). */
export function tabRoutes(): string[] {
  return adminNav.flatMap((s) => s.tabs.map((x) => x.route))
}

/**
 * When `route` is a tab the admin may not open, the first tab of the same
 * section they may open (null when the route is allowed or not a tab).
 */
export function permittedFallback(route: string | null | undefined, perms: PermissionList): string | null {
  const loc = locateRoute(route)
  if (!loc?.tab || hasAny(perms, loc.tab.perms)) return null
  return permittedTabs(loc.section, perms)[0]?.route ?? null
}

/** Where an admin lands after sign-in: the overview, else the first section they can open. */
export function landingRoute(perms: PermissionList): string | null {
  return visibleSections(perms)[0]?.route ?? null
}
