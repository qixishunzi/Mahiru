import type { Component } from 'vue'
import type { RouteRecordRaw } from 'vue-router'
import { LEGACY_ROUTES, flat } from './legacy'

declare module 'vue-router' {
  interface RouteMeta {
    /** i18n key of the page title. */
    title?: string
    /** Admin permissions required (any of). */
    perms?: string[]
    realm?: 'admin' | 'user' | 'public'
    /** Sidebar section (layouts/nav.ts) the page belongs to. */
    section?: string
  }
}

// Lazy route components: each page becomes its own chunk.
type PageModule = { default: Component }
const adminPages = import.meta.glob<PageModule>('../pages/admin/**/*.vue')
const userPages = import.meta.glob<PageModule>('../pages/user/*.vue')

function lazy(map: Record<string, () => Promise<PageModule>>, key: string) {
  const loader = map[key]
  if (!loader) throw new Error(`route component not found: ${key}`)
  return loader
}

const A = (p: string) => lazy(adminPages, `../pages/admin/${p}.vue`)

const page = (path: string, name: string, file: string, title: string, perms: string[]): RouteRecordRaw => ({
  path,
  name,
  component: A(file),
  meta: { title, perms, realm: 'admin' },
})

/** A sidebar section whose pages are tabs (layouts/HubView.vue renders the tab bar). */
const hub = (path: string, section: string, children: RouteRecordRaw[]): RouteRecordRaw => ({
  path,
  component: () => import('../layouts/HubView.vue'),
  meta: { section, realm: 'admin' },
  children,
})

/** A single-page section. */
const single = (path: string, name: string, file: string, title: string, perms: string[]): RouteRecordRaw => ({
  ...page(path, name, file, title, perms),
  meta: { title, perms, realm: 'admin', section: name },
})

export const adminChildren: RouteRecordRaw[] = [
  { path: '', redirect: { name: 'dashboard' } },

  hub('dashboard', 'overview', [
    page('', 'dashboard', 'dashboard/DashboardPage', 'nav.items.dashboard', ['dashboard:read']),
    page('traffic', 'traffic', 'traffic/TrafficPage', 'nav.items.traffic', ['traffic:read']),
    page('topology', 'topology', 'topology/GlobalTopologyPage', 'nav.items.topology', ['dashboard:read']),
    page('events', 'events', 'events/EventsPage', 'nav.items.events', ['alerts:read']),
  ]),

  single('servers', 'servers', 'servers/ServersPage', 'nav.items.servers', ['servers:read']),

  hub('nodes', 'nodes', [
    page('', 'nodes', 'nodes/NodesPage', 'nav.items.nodes', ['nodes:read']),
    page('groups', 'node-groups', 'node-groups/NodeGroupsPage', 'nav.items.nodeGroups', ['node_groups:read']),
    page('outbounds', 'outbounds', 'outbounds/OutboundsPage', 'nav.items.outbounds', ['outbounds:read']),
    page('external', 'external', 'external/ExternalPage', 'nav.items.external', ['external:read']),
    page('ip', 'ip-resources', 'ip/IpResourcesPage', 'nav.items.ipResources', ['servers:read']),
    page('speedtests', 'speedtests', 'speedtests/SpeedtestsPage', 'nav.items.speedtests', ['speedtests:read']),
  ]),

  hub('forward', 'forward', [
    page('', 'forward-chains', 'chains/ForwardChainsPage', 'nav.items.forwardChains', ['chains:read']),
    page('private-links', 'private-links', 'private-links/PrivateLinksPage', 'nav.items.privateLinks', [
      'private_links:read',
      'wireguard:read',
    ]),
    page('proxy-chains', 'proxy-chains', 'chains/ProxyChainsPage', 'nav.items.proxyChains', ['chains:read', 'outbounds:read']),
    page('lb', 'lb-policies', 'lb/LbPoliciesPage', 'nav.items.loadBalance', ['lb_policies:read']),
  ]),
  // a server's port forwards live in its dialog (服务器 → 转发); this list of all of them stays reachable from links
  {
    ...page('forward/rules', 'forward-rules', 'forward/ForwardRulesPage', 'nav.items.forwardRules', ['forwards:read']),
    meta: { title: 'nav.items.forwardRules', perms: ['forwards:read'], realm: 'admin', section: 'forward' },
  },
  // the visual chain editor keeps a full-width page of its own
  {
    ...page('forward/editor/:id?', 'chain-editor', 'chains/ChainEditorPage', 'nav.items.chainEditor', ['chains:read']),
    meta: { title: 'nav.items.chainEditor', perms: ['chains:read'], realm: 'admin', section: 'forward' },
  },

  // routing is configured per server (服务器 → 路由): split rules, outbounds, DNS, load balancing

  hub('users', 'users', [
    page('', 'users', 'users/UsersPage', 'nav.items.users', ['users:read']),
    page('exits', 'user-exits', 'user-exits/UserExitsPage', 'nav.items.userExits', ['user_exits:read']),
  ]),

  single('traffic-monitor', 'traffic-monitor', 'traffic-monitor/TrafficMonitorPage', 'nav.items.trafficMonitor', ['traffic:monitor']),

  single('plans', 'plans', 'plans/PlansPage', 'nav.items.plans', ['plans:read']),

  hub('subscriptions', 'subscriptions', [
    page('', 'subscriptions', 'subscriptions/SubscriptionsPage', 'nav.items.subscriptions', ['subscriptions:read']),
    page('templates', 'subscription-templates', 'sub-templates/SubTemplatesPage', 'nav.items.subTemplates', ['sub_templates:read']),
  ]),
  {
    ...page('subscriptions/templates/:id', 'sub-template-editor', 'sub-templates/SubTemplateEditorPage', 'nav.items.subTemplates', [
      'sub_templates:read',
    ]),
    meta: { title: 'nav.items.subTemplates', perms: ['sub_templates:read'], realm: 'admin', section: 'subscriptions' },
  },

  hub('certificates', 'certificates', [
    page('', 'certificates', 'certificates/CertificatesPage', 'nav.items.certificates', ['certificates:read']),
    page('domains', 'domains', 'domains/DomainsPage', 'nav.items.domains', ['domains:read']),
    page('dns-providers', 'dns-providers', 'dns/DnsProvidersPage', 'nav.items.dnsProviders', ['dns:read']),
    page('nginx', 'nginx', 'nginx/NginxPage', 'nav.items.nginx', ['nginx:read']),
  ]),

  single('announcements', 'announcements', 'announcements/AnnouncementsPage', 'nav.items.announcements', ['announcements:read']),

  single('logs', 'logs', 'logs/LogsPage', 'nav.items.logs', ['logs:read', 'audit:read']),

  hub('system', 'system', [
    page('', 'settings', 'settings/SettingsPage', 'nav.items.settings', ['settings:read']),
    page('update', 'panel-update', 'updates/PanelUpdatePage', 'nav.items.panelUpdate', ['updates:read']),
    page('admins', 'admins', 'admins/AdminsPage', 'nav.items.admins', ['admins:read', 'roles:read']),
    page('api-tokens', 'api-tokens', 'api-tokens/ApiTokensPage', 'nav.items.apiTokens', ['api_tokens:read']),
    page('alerts', 'alerts', 'alerts/AlertsPage', 'nav.items.alerts', ['alerts:read', 'notifications:read']),
    page('backups', 'backups', 'backups/BackupsPage', 'nav.items.backups', ['backups:read']),
    page('tasks', 'tasks', 'tasks/TasksPage', 'nav.items.tasks', ['tasks:read']),
    page('rule-sets', 'rule-sets', 'rule-sets/RuleSetsPage', 'nav.items.ruleSets', ['rule_sets:read']),
  ]),

  page('profile', 'profile', 'profile/ProfilePage', 'nav.items.profile', []),
  page('r/:resource', 'resource', 'GenericResourcePage', 'nav.items.resource', []),

  // old URLs → new homes
  ...LEGACY_ROUTES.map((r): RouteRecordRaw => ({ path: r.path, redirect: (to) => r.to(flat(to.params), flat(to.query)) })),

  {
    path: ':pathMatch(.*)*',
    name: 'admin-not-found',
    component: () => import('../pages/NotFoundPage.vue'),
    meta: { title: 'state.notFoundTitle', realm: 'admin' },
  },
]

const U = (p: string) => lazy(userPages, `../pages/user/${p}.vue`)
const user = (path: string, name: string, file: string, title: string): RouteRecordRaw => ({
  path,
  name,
  component: U(file),
  meta: { title, realm: 'user' },
})

export const routes: RouteRecordRaw[] = [
  { path: '/', redirect: '/user' },
  {
    path: '/setup',
    name: 'setup',
    component: () => import('../pages/setup/SetupPage.vue'),
    meta: { title: 'setup.title', realm: 'public' },
  },
  // one login page for administrators and users
  { path: '/admin/login', name: 'admin-login', redirect: (to) => ({ path: '/login', query: to.query }) },
  { path: '/admin', component: () => import('../layouts/AdminLayout.vue'), meta: { realm: 'admin' }, children: adminChildren },
  {
    path: '/login',
    name: 'user-login',
    component: () => import('../pages/auth/LoginPage.vue'),
    meta: { title: 'auth.login', realm: 'public' },
  },
  {
    path: '/invite/:token',
    name: 'user-invite',
    component: () => import('../pages/user/UserInvitePage.vue'),
    meta: { title: 'invite.title', realm: 'public' },
  },
  // the Telegram Mini App: signs in with Telegram's launch data, then the user center
  {
    path: '/tg',
    name: 'telegram-mini-app',
    component: () => import('../pages/auth/TelegramMiniAppPage.vue'),
    meta: { title: 'tg.title', realm: 'public' },
  },
  // accounts are created by administrators or through invite links
  { path: '/register', redirect: { name: 'user-login' } },
  {
    path: '/user',
    component: () => import('../layouts/UserLayout.vue'),
    meta: { realm: 'user' },
    children: [
      user('', 'user-home', 'UserOverviewPage', 'uc.nav.overview'),
      user('nodes', 'user-nodes', 'UserNodesPage', 'uc.nav.nodes'),
      user('subscriptions', 'user-subscriptions', 'UserSubscriptionsPage', 'uc.nav.subscriptions'),
      user('templates', 'user-templates', 'UserTemplatesPage', 'uc.nav.templates'),
      user('tutorial', 'user-tutorial', 'UserTutorialPage', 'uc.nav.tutorial'),
      user('announcements', 'user-announcements', 'UserAnnouncementsPage', 'uc.nav.announcements'),
      user('profile', 'user-profile', 'UserProfilePage', 'uc.nav.profile'),
      user('logs', 'user-logs', 'UserLogsPage', 'uc.nav.logs'),
      user('forward-rules', 'user-forward-rules', 'UserForwardRulesPage', 'uc.nav.forwardRules'),
      user('exit-bindings', 'user-exit-bindings', 'UserExitBindingsPage', 'uc.nav.exitBindings'),
      user('external-nodes', 'user-external-nodes', 'UserExternalNodesPage', 'uc.nav.externalNodes'),
    ],
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('../pages/NotFoundPage.vue'),
    meta: { title: 'state.notFoundTitle', realm: 'public' },
  },
]
