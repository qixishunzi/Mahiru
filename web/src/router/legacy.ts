// Old admin URLs (before the navigation was consolidated into ten sections)
// and where they live now. Bookmarks, notification links and deep links keep
// working: every entry becomes a redirect route under /admin.

export type Query = Record<string, string>

export interface Target {
  name: string
  params?: Record<string, string>
  query?: Query
}

export interface LegacyRoute {
  /** Path relative to /admin. */
  path: string
  to: (params: Record<string, string>, query: Query) => Target
}

/** Old server-detail tabs → server drawer tabs. */
export const SERVER_TAB_MAP: Record<string, string> = {
  overview: 'overview',
  metrics: 'overview',
  network: 'overview',
  cores: 'overview',
  config: 'agent',
  bundle: 'agent',
  tasks: 'logs',
  logs: 'logs',
}

/** Old user-detail tabs → user drawer tabs. */
export const USER_TAB_MAP: Record<string, string> = {
  entitlements: 'plans',
  nodes: 'nodes',
  subscriptions: 'subscriptions',
  traffic: 'traffic',
  ledger: 'traffic',
  profile: 'overview',
}

/** Only the listed keys that are present. */
function only(query: Query, ...keys: string[]): Query {
  const out: Query = {}
  for (const k of keys) if (query[k]) out[k] = query[k]!
  return out
}

function without(query: Query, ...keys: string[]): Query {
  const out = { ...query }
  for (const k of keys) delete out[k]
  return out
}

/** Same route name, new path; the query string is kept. */
const moved =
  (name: string) =>
  (_p: Record<string, string>, query: Query): Target => ({ name, query })

export const LEGACY_ROUTES: LegacyRoute[] = [
  // overview
  { path: 'topology', to: moved('topology') },
  { path: 'events', to: moved('events') },
  { path: 'traffic', to: moved('traffic') },
  // servers (monitoring and the detail page became the card grid + drawer)
  { path: 'monitoring', to: (_p, q) => ({ name: 'servers', query: without(q, 'tab') }) },
  { path: 'users/monitor', to: (_p, q) => ({ name: 'traffic-monitor', query: q }) },
  {
    path: 'servers/:id',
    to: (p, q) => {
      const stab = SERVER_TAB_MAP[q.tab ?? ''] ?? ''
      return { name: 'servers', query: { ...without(q, 'tab'), server: p.id ?? '', ...(stab && stab !== 'overview' ? { stab } : {}) } }
    },
  },
  // nodes (inbounds are configured inside the node wizard)
  { path: 'inbounds', to: (_p, q) => ({ name: 'nodes', query: only(q, 'server_id') }) },
  { path: 'inbounds/new', to: (_p, q) => ({ name: 'nodes', query: { create: '1', ...only(q, 'server_id') } }) },
  { path: 'inbounds/:id/edit', to: (p) => ({ name: 'nodes', query: { inbound: p.id ?? '' } }) },
  { path: 'speedtests', to: moved('speedtests') },
  { path: 'node-groups', to: moved('node-groups') },
  { path: 'outbounds', to: moved('outbounds') },
  { path: 'external', to: moved('external') },
  { path: 'ip-resources', to: moved('ip-resources') },
  // forwarding
  { path: 'forward-rules', to: moved('forward-rules') },
  { path: 'forward/chains', to: (_p, q) => ({ name: 'forward-chains', query: q }) },
  { path: 'forward-chains', to: moved('forward-chains') },
  { path: 'chain-editor/:id?', to: (p, q) => ({ name: 'chain-editor', params: only(p, 'id'), query: q }) },
  { path: 'proxy-chains', to: moved('proxy-chains') },
  { path: 'private-links', to: moved('private-links') },
  // routing
  { path: 'user-exits', to: moved('user-exits') },
  { path: 'lb-policies', to: moved('lb-policies') },
  { path: 'rule-sets', to: moved('rule-sets') },
  { path: 'dns', to: (_p, q) => ({ name: q.tab === 'providers' ? 'dns-providers' : 'servers', query: without(q, 'tab') }) },
  // the routing section moved: rules, outbounds, DNS and balancers into each server, the rest to users / system
  { path: 'routing', to: moved('servers') },
  { path: 'routing/user-exits', to: moved('user-exits') },
  { path: 'routing/load-balance', to: moved('servers') },
  { path: 'routing/dns', to: moved('servers') },
  { path: 'routing/rule-sets', to: moved('rule-sets') },
  // users (the detail page became a drawer)
  {
    path: 'users/:id',
    to: (p, q) => {
      const utab = USER_TAB_MAP[q.tab ?? ''] ?? ''
      return { name: 'users', query: { ...without(q, 'tab'), user: p.id ?? '', ...(utab && utab !== 'overview' ? { utab } : {}) } }
    },
  },
  { path: 'user-groups', to: () => ({ name: 'users', query: {} }) },
  // subscriptions
  { path: 'subscription-templates', to: moved('subscription-templates') },
  { path: 'subscription-templates/:id', to: (p, q) => ({ name: 'sub-template-editor', params: { id: p.id ?? '' }, query: q }) },
  // certificates & domains
  { path: 'domains', to: moved('domains') },
  { path: 'nginx', to: moved('nginx') },
  // system
  { path: 'settings', to: moved('settings') },
  { path: 'admins', to: moved('admins') },
  { path: 'api-tokens', to: moved('api-tokens') },
  { path: 'alerts', to: moved('alerts') },
  { path: 'notifications', to: (_p, q) => ({ name: 'alerts', query: { ...q, tab: 'channels' } }) },
  { path: 'backups', to: moved('backups') },
  // agent upgrades are on the server cards and in the server dialog
  { path: 'updates', to: moved('servers') },
  { path: 'system/updates', to: moved('servers') },
  { path: 'system/logs', to: (_p, q) => ({ name: 'logs', query: q }) },
  { path: 'tasks', to: moved('tasks') },
]

/** Flattens a vue-router query / params object into plain strings (first value wins). */
export function flat(obj: Record<string, unknown>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(obj)) {
    const s = Array.isArray(v) ? v[0] : v
    if (typeof s === 'string' && s !== '') out[k] = s
  }
  return out
}
