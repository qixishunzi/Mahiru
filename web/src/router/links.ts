import type { RouteLocationRaw } from 'vue-router'

// Where to navigate for a given resource (and optional id). Every list page
// built on ResourcePage honours `?open=<id>` by opening that row's editor;
// servers, users and nodes open their detail drawer instead, so references
// and drill-downs can link to any object.

type Builder = (id: string) => RouteLocationRaw

const DETAIL: Record<string, Builder> = {
  servers: (id) => ({ name: 'servers', query: { server: id } }),
  users: (id) => ({ name: 'users', query: { user: id } }),
  nodes: (id) => ({ name: 'nodes', query: { node: id } }),
  // an inbound is edited in the node wizard
  inbounds: (id) => ({ name: 'nodes', query: { inbound: id } }),
  'forward-chains': (id) => ({ name: 'chain-editor', params: { id } }),
  'subscription-templates': (id) => ({ name: 'sub-template-editor', params: { id } }),
  // SubscriptionsPage lists only the admin's own subscriptions; specific IDs open in GenericResourcePage.
  subscriptions: (id) => ({ name: 'resource', params: { resource: 'subscriptions' }, query: { open: id } }),
}

const PAGE: Record<string, { name: string; query?: Record<string, string> }> = {
  servers: { name: 'servers' },
  'server-groups': { name: 'servers', query: { tab: 'groups' } },
  'server-addresses': { name: 'ip-resources' },
  nodes: { name: 'nodes' },
  inbounds: { name: 'nodes' },
  outbounds: { name: 'outbounds' },
  'node-groups': { name: 'node-groups' },
  'external-subscriptions': { name: 'external', query: { tab: 'subscriptions' } },
  'external-nodes': { name: 'external', query: { tab: 'nodes' } },
  'speedtest-tasks': { name: 'speedtests' },
  'forward-rules': { name: 'forward-rules' },
  'forward-chains': { name: 'forward-chains' },
  // routing lives in each server's dialog
  'routing-policies': { name: 'servers' },
  'routing-rules': { name: 'servers' },
  'user-exits': { name: 'user-exits' },
  'lb-policies': { name: 'lb-policies' },
  'private-links': { name: 'private-links', query: { tab: 'links' } },
  'wireguard-interfaces': { name: 'private-links', query: { tab: 'interfaces' } },
  'wireguard-peers': { name: 'private-links', query: { tab: 'peers' } },
  users: { name: 'users' },
  plans: { name: 'plans' },
  subscriptions: { name: 'subscriptions' },
  'subscription-templates': { name: 'subscription-templates' },
  'dns-policies': { name: 'servers' },
  'dns-providers': { name: 'dns-providers' },
  domains: { name: 'domains', query: { tab: 'domains' } },
  'dns-records': { name: 'domains', query: { tab: 'records' } },
  certificates: { name: 'certificates' },
  'rule-sets': { name: 'rule-sets' },
  'nginx-services': { name: 'nginx' },
  'alert-rules': { name: 'alerts', query: { tab: 'rules' } },
  'notification-channels': { name: 'alerts', query: { tab: 'channels' } },
  announcements: { name: 'announcements' },
  admins: { name: 'admins', query: { tab: 'admins' } },
  roles: { name: 'admins', query: { tab: 'roles' } },
  'api-tokens': { name: 'api-tokens' },
  backups: { name: 'backups' },
  tasks: { name: 'tasks' },
}

/** Route for a resource list, or for one object when `id` is given. */
export function resourceLink(resource: string, id?: string | null): RouteLocationRaw {
  if (id && DETAIL[resource]) return DETAIL[resource](id)
  const page = PAGE[resource]
  if (page) return { name: page.name, query: { ...(page.query ?? {}), ...(id ? { open: id } : {}) } }
  return { name: 'resource', params: { resource }, query: id ? { open: id } : {} }
}
