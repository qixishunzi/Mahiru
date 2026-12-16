// Shared API types mirroring the Go JSON shapes (internal/model, internal/crud,
// internal/protocol, internal/settings and docs/API.md).
//
// Conventions:
// - Go `*T` and nil slices / maps marshal to `null`, so such fields are `T | null`.
// - `omitempty` fields are optional.
// - Times are RFC 3339 strings (UTC).
// - Secret fields (pkg/secret.String) are returned as "" or "******".

export type ID = string
export type ISODate = string
/** A JSON array column whose Go value may be nil. */
export type List<T> = T[] | null
export type JSONObject = Record<string, unknown>

// ---------------------------------------------------------------------------
// Envelope / errors
// ---------------------------------------------------------------------------

export interface PageMeta {
  page: number
  page_size: number
  total: number
}

export interface FieldError {
  field: string
  message: string
}

export interface Reference {
  type: string
  id: ID
  name?: string
}

export interface ApiErrorBody {
  code: string
  message: string
  details?: FieldError[]
  references?: Reference[]
  request_id?: string
}

export interface Paged<T> {
  items: T[]
  meta: PageMeta
}

export interface ListQuery {
  page?: number
  page_size?: number
  q?: string
  sort?: string
  order?: 'asc' | 'desc'
  [filter: string]: string | number | boolean | undefined | null
}

// ---------------------------------------------------------------------------
// Resource metadata (internal/crud)
// ---------------------------------------------------------------------------

export type FieldType =
  | 'string'
  | 'text'
  | 'int'
  | 'float'
  | 'bool'
  | 'enum'
  | 'ref'
  | 'refs'
  | 'tags'
  | 'json'
  | 'datetime'
  | 'bytes'
  | 'bps'
  | 'secret'
  | 'code'
  | 'cidrs'

export interface MetaField {
  name: string
  type: FieldType
  enum?: string[]
  ref?: string
  required?: boolean
  list?: boolean
  filter?: boolean
  search?: boolean
  sort?: boolean
  read_only?: boolean
  immutable?: boolean
  hidden?: boolean
  group?: string
  min?: number
  max?: number
  default?: unknown
  /** Stored and shown, but not enforced by the data plane yet (forms warn). */
  not_enforced?: boolean
}

export interface ResourceMeta {
  name: string
  perm: string
  fields: MetaField[]
  default_sort: string
  can_create: boolean
  can_update: boolean
  can_delete: boolean
  batch_actions: string[]
}

export interface BatchRequest {
  action: string
  ids: ID[]
  payload?: unknown
}

export interface BatchResultItem {
  id: ID
  ok: boolean
  error?: ApiErrorBody
}

/** Generic resource object as returned by the CRUD engine. */
export interface ResourceRow extends JSONObject {
  id: ID
}

// ---------------------------------------------------------------------------
// System / settings
// ---------------------------------------------------------------------------

export interface SystemInfo {
  name: string
  /** Panel icon version (0 = the built-in icon); part of the icon address. */
  icon_version?: number
  version: string
  initialized: boolean
  default_locale?: string
  telegram_mini_app?: boolean
}

export interface SetupInput {
  token: string
  site_name: string
  public_url: string
  agent_url: string
  admin_username: string
  admin_password: string
  admin_email: string
  locale: string
}

export interface SiteSettings {
  name: string
  /** 时区 (IANA name): calendar days and months of traffic, plan and server quota resets */
  timezone?: string
  public_url: string
  agent_url: string
  subscription_url: string
  initialized: boolean
  default_locale: string
  offline_grace_sec: number
  offline_budget_bytes: number
  traffic_retain_days: number
  metrics_retain_days: number
  audit_retain_days: number
  monitor_retain_days?: number
  monitor_notice?: boolean
  mcp_enabled: boolean
  telegram_mini_app: boolean
  sub_rate_per_min: number
  /** 用户入口: the user center is served on the subscription address too. */
  user_portal_on_subscription?: boolean
  /** With the user entrance: users cannot sign in on the panel address. */
  block_user_login_on_panel?: boolean
  /** 真实 IP: "" auto, direct, proxy, cloudflare, edgeone, esa, header */
  real_ip_mode?: string
  real_ip_header?: string
  real_ip_trusted?: string[] | null
  real_ip_trust_all?: boolean
  /** 延迟检测: tcp (default) / icmp / http, measured on each node's server */
  latency_type?: string
  /** "" = the panel */
  latency_target?: string
  /** 测速来源: speedtest (default) / cloudflare / panel */
  speed_source?: string
  /** default 自动限速 rules of plans that set none */
  auto_limits?: AutoLimitRule[] | null
}

/** One 自动限速 rule: speeds in bits per second. */
export interface AutoLimitRule {
  trigger: 'sustained' | 'burst'
  threshold_bps: number
  limit_bps: number
  duration_sec?: number
  window_sec?: number
  count?: number
  limit_sec: number
}

export interface TelegramSettings {
  enabled: boolean
  bot_token: string
  /** the bot's @username, read from Telegram */
  bot_name: string
  /** 通知推送: what the bot sends to bound administrators */
  notify?: TelegramNotify
}

export interface TelegramNotify {
  alerts: boolean
  server_status: boolean
  login: boolean
  subscription: boolean
  daily: boolean
  /** "20:00", the panel's time zone */
  daily_at: string
}

export interface BackupSettings {
  schedule: string
  keep: number
  encrypt: boolean
  passphrase: string
  storage: string
  /** Remote copies (a local copy is always kept). */
  targets?: string[] | null
  s3: Record<string, string> | null
  r2: Record<string, string> | null
  webdav: Record<string, string> | null
  gdrive: Record<string, string> | null
}

// ---------------------------------------------------------------------------
// Base
// ---------------------------------------------------------------------------

export interface Base {
  id: ID
  created_at: ISODate
  updated_at: ISODate
}

// ---------------------------------------------------------------------------
// Identity (internal/model/identity.go)
// ---------------------------------------------------------------------------

export interface Role extends Base {
  name: string
  description: string
  builtin: boolean
  permissions: List<string>
}

export interface Admin extends Base {
  username: string
  email: string
  role_id: ID
  status: string
  totp_enabled: boolean
  telegram_id?: number | null
  last_login_at: ISODate | null
  last_login_ip: string
  avatar_version?: number
  remark: string
}

/** GET /admin/auth/me and POST /admin/auth/login. */
export interface AdminMe extends Admin {
  role: string
  permissions: string[] | null
  csrf_token: string
}

export interface AdminLoginInput {
  username: string
  password: string
  totp_code?: string
  recovery_code?: string
  /** Cloudflare Turnstile token, when the panel requires the check. */
  captcha_token?: string
}

export interface Session extends Base {
  subject_kind: string
  subject_id: ID
  ip: string
  user_agent: string
  expires_at: ISODate
  last_seen_at: ISODate
  mfa_verified: boolean
}

export interface AdminSession extends Session {
  current: boolean
}

export interface TotpSetup {
  secret: string
  otpauth_url: string
}

export interface PermissionCatalog {
  permissions: string[]
  resources: string[]
  special: string[]
}

export interface UserGroup extends Base {
  name: string
  description: string
  sort: number
}

/** A limit on one node: a missing field inherits the next level, 0 = unlimited; speed in bits per second, both directions. */
export interface NodeLimitOverride {
  speed_bps?: number | null
  conn_limit?: number | null
}

export interface User extends Base {
  /** the administrator this account belongs to (an administrator is also a user) */
  admin_id?: string | null
  username: string
  email: string | null
  group_id: ID | null
  parent_id: ID | null
  status: string
  speed_up_bps: number
  speed_down_bps: number
  conn_limit: number
  device_limit: number
  /** 节点限速: the user's own per-node limits, above every other level. */
  node_limits?: Record<string, NodeLimitOverride> | null
  ratio_num: number
  ratio_den: number
  telegram_id: number | null
  remark: string
  last_login_at: ISODate | null
  last_active_at: ISODate | null
  banned_reason: string
  avatar_version?: number
  /** Admin list only: names of the active plans, billed traffic (limit -1 = unlimited), nearest expiry. */
  plans?: string[]
  traffic_used?: number
  traffic_limit?: number
  plan_expires_at?: ISODate | null
  /** Admin list only: traffic this calendar month (UTC). */
  month_up?: number
  month_down?: number
}

/** A user's live presence across the online servers. */
export interface UserOnline {
  conns: number
  ips: string[]
  up_bps: number
  down_bps: number
  /** names of the servers they are connected to */
  servers: string[]
  /** unix time an automatic speed limit (自动限速) ends */
  auto_until?: number
  /** the nodes they use now, most connections first; `server` entries come from agents too old to count per node */
  nodes?: { id: string; name: string; conns: number; server?: boolean }[] | null
}

export interface APIToken extends Base {
  name: string
  admin_id: ID
  prefix: string
  scopes: List<string>
  expires_at: ISODate | null
  revoked_at: ISODate | null
  allowed_cidrs: List<string>
  rate_per_min: number
  last_used_at: ISODate | null
  last_used_ip: string
  use_count: number
  mcp: boolean
}

export interface APITokenInput {
  name: string
  scopes: string[]
  expires_at: ISODate | null
  allowed_cidrs: string[]
  rate_per_min: number
  mcp: boolean
}

/** POST /api-tokens and /api-tokens/{id}/rotate. The plaintext is shown once. */
export interface IssuedAPIToken {
  token: string
  api_token: APIToken
}

export interface AuditLog extends Base {
  actor_kind: string
  actor_id: ID
  actor_name: string
  action: string
  resource_type: string
  resource_id: ID
  summary: string
  diff: JSONObject | null
  result: string
  error: string
  ip: string
  request_id: string
}

export interface LoginLog {
  id: number
  subject_kind: string
  subject_id: ID
  username: string
  ip: string
  user_agent: string
  success: boolean
  reason: string
  at: ISODate
}

// ---------------------------------------------------------------------------
// Servers (internal/model/server.go)
// ---------------------------------------------------------------------------

export interface ServerGroup extends Base {
  name: string
  description: string
  sort: number
}

export interface CoreCapability {
  installed: boolean
  version?: string
  tags?: string[]
  path?: string
}

export interface ServerCapabilities {
  cores?: Record<string, CoreCapability>
  nftables: boolean
  tc: boolean
  wireguard: boolean
  nginx?: string
  systemd: boolean
  /** systemd | openrc */
  init?: string
  /** lxc, openvz, docker… ("" on a VM) */
  container?: string
  traceroute: boolean
  mtr: boolean
  ipv6: boolean
  package_manager?: string
  root: boolean
  forward_engines?: string[]
}

export interface Server extends Base {
  /** 流量监听: record destinations of user connections on this server. */
  traffic_monitor?: boolean
  /** Admin list: the agent version the panel can install on this server ('' when it has no binary for its architecture). */
  agent_latest?: string
  /** Checksum of the running agent binary (reported when it connects). */
  agent_sha256?: string
  /** Admin list: the agent runs exactly the binary the panel ships; null = unknown. */
  agent_current?: boolean | null
  name: string
  group_id: ID | null
  tags: List<string>
  roles: List<string>
  remark: string
  region: string
  country_code: string
  status: string
  maintenance: boolean
  comm_address: string
  public_ipv4: string
  public_ipv6: string
  port_range_start: number
  port_range_end: number
  bandwidth_mbps: number
  monthly_quota_bytes: number
  quota_reset_day: number
  quota_used_bytes: number
  quota_cycle_start: ISODate | null
  expire_at: ISODate | null
  renew_note: string
  agent_version: string
  hostname: string
  os: string
  kernel: string
  arch: string
  cpu_model: string
  cpu_cores: number
  mem_total: number
  disk_total: number
  boot_time: ISODate | null
  connected_via: string
  connected_at: ISODate | null
  last_heartbeat_at: ISODate | null
  desired_revision: number
  desired_digest: string
  applied_revision: number
  applied_digest: string
  last_apply_error: string
  capabilities: ServerCapabilities | null
  last_metrics: JSONObject | null
  offline_grace_sec: number
}

export interface ServerInterface extends Base {
  server_id: ID
  name: string
  mac: string
  mtu: number
  up: boolean
  addresses: List<string>
  rx_bytes: number
  tx_bytes: number
  rx_rate: number
  tx_rate: number
}

export interface ServerAddress extends Base {
  server_id: ID
  interface: string
  address: string
  family: number
  scope: string
  label: string
  source: string
  egress: boolean
}

export interface ServerMetric {
  id: number
  server_id: ID
  ts: ISODate
  cpu: number
  load1: number
  mem_used: number
  mem_total: number
  swap_used: number
  swap_total: number
  disk_used: number
  disk_total: number
  net_rx_rate: number
  net_tx_rate: number
  tcp_conns: number
  udp_conns: number
  bucket: string
}

export interface CoreInstance extends Base {
  server_id: ID
  name: string
  kind: string
  version: string
  installed_version: string
  status: string
  api_port: number
  log_level: string
  overrides: JSONObject | null
  enabled: boolean
  remark: string
}

export interface ConfigRevision extends Base {
  server_id: ID
  revision: number
  digest: string
  status: string
  error: string
  stage: string
  reason: string
  deployment_id: ID | null
  applied_at: ISODate | null
}

export interface AgentTask extends Base {
  server_id: ID
  kind: string
  params: JSONObject | null
  status: string
  progress: number
  message: string
  result: JSONObject | null
  error: string
  attempts: number
  max_attempts: number
  timeout_sec: number
  depends_on: List<string>
  idempotency_key: string | null
  created_by: string
  dispatched_at: ISODate | null
  started_at: ISODate | null
  finished_at: ISODate | null
}

export interface DeployStage {
  server_id: ID
  from_revision: number
  to_revision: number
  status: string
  error?: string
}

export interface Deployment extends Base {
  kind: string
  ref_id: ID
  version: number
  status: string
  phase: string
  stages: List<DeployStage>
  error: string
  created_by: string
  finished_at: ISODate | null
}

/** POST /servers/{id}/registration-token */
export interface RegistrationTokenResult {
  token: string
  expires_at: ISODate
  install_command: string
}

/** GET /servers/{id}/state */
export interface ServerState {
  desired_revision: number
  desired_digest: string
  applied_revision: number
  applied_digest: string
  in_sync: boolean
  last_apply_error: string
  online: boolean
  connected_via: string
  last_heartbeat_at: ISODate | null
}

export interface TaskInput {
  kind: string
  params: JSONObject
}

// ---------------------------------------------------------------------------
// Specs (internal/model/spec.go)
// ---------------------------------------------------------------------------

export interface TransportSpec {
  type: string
  path?: string
  host?: string
  headers?: Record<string, string>
  service_name?: string
  mode?: string
  max_early_data?: number
  early_data_header?: string
}

export interface RealitySpec {
  public_key?: string
  short_ids?: string[]
  short_id?: string
  dest?: string
  server_names?: string[]
  spider_x?: string
  max_time_diff_ms?: number
}

export interface SecuritySpec {
  type: string
  sni?: string
  server_names?: string[]
  alpn?: string[]
  fingerprint?: string
  allow_insecure?: boolean
  min_version?: string
  certificate_id?: string
  reality?: RealitySpec
  ech?: boolean
}

export interface MuxSpec {
  enabled: boolean
  protocol?: string
  max_connections?: number
  max_streams?: number
  padding?: boolean
}

export interface WireGuardSpec {
  private_key?: string
  peer_public_key?: string
  preshared_key?: string
  address?: string[]
  allowed_ips?: string[]
  mtu?: number
  reserved?: number[]
  keepalive?: number
}

export interface ShadowTLSSpec {
  password?: string
  handshake?: string
}

export interface ProxySpec {
  protocol: string
  server: string
  port: number
  ports?: string
  uuid?: string
  password?: string
  username?: string
  method?: string
  flow?: string
  security?: string
  transport: TransportSpec
  tls: SecuritySpec
  obfs?: string
  obfs_password?: string
  up_mbps?: number
  down_mbps?: number
  hop_interval_sec?: number
  congestion_control?: string
  udp_relay_mode?: string
  zero_rtt?: boolean
  shadow_tls?: ShadowTLSSpec | null
  wireguard?: WireGuardSpec | null
  mux?: MuxSpec | null
  udp: boolean
}

export interface RouteMatch {
  domain?: string[]
  domain_suffix?: string[]
  domain_keyword?: string[]
  domain_regex?: string[]
  ip_cidr?: string[]
  ip_version?: number
  geoip?: string[]
  geosite?: string[]
  asn?: number[]
  network?: string
  port?: string[]
  source_ip?: string[]
  source_port?: string[]
  inbound_tags?: string[]
  users?: string[]
  user_groups?: string[]
  protocol?: string[]
  rule_sets?: string[]
}

export type RouteActionType =
  | 'direct'
  | 'block'
  | 'outbound'
  | 'node'
  | 'chain'
  | 'egress_ip'
  | 'interface'
  | 'balance'
  | 'failover'
  | 'dns'

export interface RouteAction {
  type: string
  outbound_id?: string
  node_id?: string
  chain_id?: string
  egress_ip?: string
  interface?: string
  dns_policy_id?: string
  members?: string[]
  strategy?: string
}

export interface HealthCheckSpec {
  enabled: boolean
  kind?: string
  interval_sec?: number
  timeout_ms?: number
  rise?: number
  fall?: number
  url?: string
  expect_status?: number
  cooldown_sec?: number
  udp_payload_hex?: string
}

export interface ForwardTarget {
  kind?: string
  address?: string
  port?: number
  node_id?: string
  server_id?: string
  weight?: number
  backup?: boolean
}

export interface ForwardACL {
  allow?: string[]
  deny?: string[]
}

export interface LBParams {
  hysteresis_pct?: number
  cooldown_sec?: number
  score_weights?: Record<string, number>
  hash_key?: string
  drain_sec?: number
  max_failover_per_min?: number
}

export interface ChainMember {
  server_id?: string
  server_group_id?: string
  address?: string
  interface?: string
  weight?: number
  backup?: boolean
}

export type ChainExitType = 'node' | 'inbound' | 'address' | 'external_node'

export interface ChainExit {
  type: ChainExitType | string
  node_id?: string
  inbound_id?: string
  address?: string
  port?: number
  external_node_id?: string
}

export interface Position {
  x: number
  y: number
}

export type ChainNodeKind = 'entry' | 'relay' | 'exit'

export interface ChainNode {
  id: string
  kind: ChainNodeKind
  label?: string
  members?: ChainMember[]
  listen_port?: number
  engine?: string
  speed_limit_bps?: number
  quota_bytes?: number
  conn_limit?: number
  exit?: ChainExit | null
  position: Position
}

export interface ChainEdge {
  id: string
  from: string
  to: string
  protocol?: string
  strategy?: string
  backup?: boolean
  lb_policy_id?: string
  connect_timeout_ms?: number
  target_port?: number
}

export interface ChainOptions {
  health_check: HealthCheckSpec
  idle_timeout_sec?: number
  drain_sec?: number
  proxy_protocol?: number
  create_nodes: boolean
  node_name_prefix?: string
  unified_entry?: boolean
}

export interface ChainGraph {
  nodes: ChainNode[]
  edges: ChainEdge[]
  options: ChainOptions
}

export type ResetKind = 'daily' | 'weekly' | 'monthly' | 'anniversary' | 'custom' | 'never' | 'manual'

export interface ResetPolicy {
  kind: ResetKind | string
  day?: number
  weekday?: number
  interval_days?: number
}

export interface PlanPermissions {
  dedicated_exit: boolean
  chain_use: boolean
  self_forward_quota: number
  self_route_node_quota: number
  external_import_quota: number
}

export interface PlanSnapshot {
  name: string
  type: string
  traffic_bytes: number
  unlimited: boolean
  speed_up_bps: number
  speed_down_bps: number
  device_limit: number
  conn_limit: number
  node_ids: List<string>
  node_group_ids: List<string>
  permissions: PlanPermissions
  ratio_num: number
  ratio_den: number
  template_id?: string
}

export interface EntitlementOverrides {
  speed_up_bps?: number | null
  speed_down_bps?: number | null
  device_limit?: number | null
  conn_limit?: number | null
  node_ids?: string[]
  ratio_num?: number
  ratio_den?: number
}

export interface GroupFilter {
  name_regex?: string
  regions?: string[]
  protocols?: string[]
  tags?: string[]
  server_ids?: string[]
  types?: string[]
  enabled?: boolean | null
  healthy?: boolean | null
}

export type ProxyGroupType = 'select' | 'url-test' | 'fallback' | 'load-balance' | 'relay'

export interface ProxyGroupSpec {
  name: string
  type: ProxyGroupType | string
  proxies?: string[]
  include_all?: boolean
  filter: GroupFilter
  url?: string
  interval_sec?: number
  tolerance?: number
  strategy?: string
  hidden?: boolean
  icon?: string
}

export interface DNSServerSpec {
  tag: string
  address: string
  detour_outbound_id?: string
  strategy?: string
  bootstrap?: string
  client_side?: boolean
}

export interface DNSRuleSpec {
  match: RouteMatch
  server: string
}

export interface AlertCondition {
  metric?: string
  op?: string
  threshold?: number
  duration_sec?: number
  days_before?: number
  percent?: number
}

// ---------------------------------------------------------------------------
// Network (internal/model/network.go)
// ---------------------------------------------------------------------------

export interface Inbound extends Base {
  server_id: ID
  core_instance_id: ID
  name: string
  tag: string
  protocol: string
  listen: string
  extra_listen: List<string>
  port: number
  transport: TransportSpec
  security: SecuritySpec
  settings: JSONObject | null
  reality_private_key: string
  ss_server_key: string
  sniffing: boolean
  enabled: boolean
  allow_anonymous: boolean
  source_acl: ForwardACL
  internal: boolean
  remark: string
}

export type OutboundKind =
  | 'direct'
  | 'block'
  | 'dns'
  | 'proxy'
  | 'landing'
  | 'node'
  | 'external'
  | 'wireguard'
  | 'group'
  | 'custom'

export interface Outbound extends Base {
  server_id: ID | null
  name: string
  tag: string
  kind: OutboundKind | string
  proxy: ProxySpec
  source_ip: string
  interface: string
  via_outbound_id: ID | null
  members: List<string>
  strategy: string
  fallback_id: ID | null
  node_id: ID | null
  external_node_id: ID | null
  landing_server_id: ID | null
  landing_inbound_id: ID | null
  link_credential_id: ID | null
  custom: JSONObject | null
  domain_strategy: string
  enabled: boolean
  health: string
  egress_ip: string
  latency_ms: number
  checked_at: ISODate | null
  remark: string
}

/** POST /inbounds/reality-targets row: a site the admin owns, checked from the server. */
export interface RealityCandidate {
  domain: string
  source: 'panel' | 'server' | 'dns' | 'certificate' | 'custom'
  ok: boolean
  tls13: boolean
  h2: boolean
  latency_ms: number
  ips: string[] | null
  /** resolves to this very server */
  self: boolean
  error?: string
}

/** GET /node-protocols row. */
export interface NodeProtocolCount {
  protocol: string
  count: number
}

/** A plan that offers a node (node list). */
export interface PlanRef {
  id: ID
  name: string
}

export interface Node extends Base {
  name: string
  /** List only: protocol / transport / security of the inbound that authenticates users ("" for external nodes). */
  protocol?: string
  transport?: string
  security?: string
  /** List only: host:port clients dial ("" while unknown). */
  connect?: string
  /** List only: plans offering the node. */
  plans?: PlanRef[]
  /** List only: where the node's users leave (its outbound or routing policy); absent = the server's default route. */
  exit_name?: string
  type: string
  server_id: ID | null
  inbound_id: ID | null
  target_node_id: ID | null
  parent_node_id: ID | null
  outbound_id: ID | null
  chain_id: ID | null
  forward_rule_id: ID | null
  routing_policy_id: ID | null
  external_node_id: ID | null
  client_chain: List<string>
  host: string
  port: number
  region: string
  country_code: string
  tags: List<string>
  group_ids: List<string>
  ratio_up_num: number
  ratio_up_den: number
  ratio_down_num: number
  ratio_down_den: number
  speed_limit_bps: number
  sort: number
  visible: boolean
  enabled: boolean
  maintenance: boolean
  health: string
  health_at: ISODate | null
  latency_ms: number
  egress_ip: string
  billing_point: boolean
  share_overrides: JSONObject | null
  owner_user_id: ID | null
  remark: string
}

export interface NodeGroup extends Base {
  name: string
  kind: string
  members: List<string>
  filter: GroupFilter
  purpose: string
  description: string
  sort: number
}

export interface UserCredential extends Base {
  user_id: ID
  node_id: ID
  identity: string
  uuid: string
  secret: string
  rotated_at: ISODate | null
}

export interface ForwardRule extends Base {
  server_id: ID
  name: string
  group_name: string
  protocol: string
  listen_addr: string
  listen_port: number
  port_count: number
  targets: List<ForwardTarget>
  strategy: string
  engine: string
  speed_limit_bps: number
  quota_bytes: number
  used_bytes: number
  conn_limit: number
  idle_timeout_sec: number
  connect_timeout_ms: number
  acl: ForwardACL
  proxy_protocol: number
  health_check: HealthCheckSpec
  lb_params: LBParams
  enabled: boolean
  chain_id: ID | null
  chain_version: number
  edge_key: string
  owner_user_id: ID | null
  managed: string
  remark: string
}

export type ChainStatusValue =
  | 'draft'
  | 'validated'
  | 'pending'
  | 'deploying'
  | 'active'
  | 'partial_failed'
  | 'rolling_back'
  | 'error'

export interface ForwardChain extends Base {
  name: string
  mode: 'port_forward' | 'proxy_chain' | string
  status: ChainStatusValue | string
  graph: ChainGraph
  version: number
  deployed_version: number
  entry_domain: string
  last_error: string
  deployment_id: ID | null
  remark: string
}

export interface LBPolicy extends Base {
  name: string
  strategy: string
  params: LBParams
  health_check: HealthCheckSpec
  remark: string
}

export type RoutingScope =
  | 'user_subaccount'
  | 'user'
  | 'plan'
  | 'node'
  | 'inbound'
  | 'core_instance'
  | 'server'
  | 'global'

export interface RoutingPolicy extends Base {
  name: string
  scope: RoutingScope | string
  scope_id: ID | null
  priority: number
  inherit: boolean
  default_action: RouteAction
  enabled: boolean
  version: number
  remark: string
}

export interface RoutingRule extends Base {
  policy_id: ID
  name: string
  group_name: string
  priority: number
  enabled: boolean
  match: RouteMatch
  action: RouteAction
  remark: string
}

export interface UserExitBinding extends Base {
  subject_kind: string
  subject_id: ID
  name: string
  exit_kind: string
  exit_ref_id: string
  egress_ip: string
  interface: string
  scope: string
  match: RouteMatch
  node_ids: List<string>
  fallback_outbound_id: ID | null
  priority: number
  enabled: boolean
  created_by_user: boolean
}

export interface PrivateLink extends Base {
  name: string
  kind: string
  server_a_id: ID
  server_b_id: ID
  address_a: string
  address_b: string
  interface_a: string
  interface_b: string
  subnet: string
  bandwidth_mbps: number
  monthly_quota_bytes: number
  used_bytes: number
  health_check: HealthCheckSpec
  fallback_link_id: ID | null
  wireguard_interface_id: ID | null
  status: string
  remark: string
}

export interface WireGuardInterface extends Base {
  server_id: ID
  name: string
  private_key: string
  public_key: string
  addresses: List<string>
  listen_port: number
  mtu: number
  table: string
  enabled: boolean
  remark: string
}

export interface WireGuardPeer extends Base {
  interface_id: ID
  name: string
  public_key: string
  preshared_key: string
  allowed_ips: List<string>
  endpoint: string
  keepalive_sec: number
  peer_server_id: ID | null
  enabled: boolean
}

// ---------------------------------------------------------------------------
// Billing (internal/model/billing.go)
// ---------------------------------------------------------------------------

export type PlanType = 'periodic' | 'one_time' | 'time' | 'unlimited' | 'permanent' | 'dedicated'

export interface Plan extends Base {
  name: string
  description: string
  type: PlanType | string
  traffic_bytes: number
  unlimited: boolean
  /** 流量统计方式: both (default), up or down */
  traffic_mode?: 'both' | 'up' | 'down'
  auto_limits?: AutoLimitRule[] | null
  duration_days: number
  fixed_expire_at: ISODate | null
  permanent: boolean
  speed_up_bps: number
  speed_down_bps: number
  device_limit: number
  conn_limit: number
  node_ids: List<string>
  node_group_ids: List<string>
  /** 节点限速: per-node limits of the plan (node id → override). */
  node_limits?: Record<string, NodeLimitOverride> | null
  permissions: PlanPermissions
  reset: ResetPolicy
  ratio_num: number
  ratio_den: number
  status: string
  sort: number
  group_name: string
  template_id: ID | null
  version: number
}

export type EntitlementStatus = 'active' | 'exhausted' | 'expired' | 'suspended' | 'cancelled' | 'pending'

export interface UserEntitlement extends Base {
  user_id: ID
  plan_id: ID
  plan_version: number
  snapshot: PlanSnapshot
  priority: number
  traffic_limit: number
  unlimited: boolean
  used_up: number
  used_down: number
  starts_at: ISODate
  expires_at: ISODate | null
  reset: ResetPolicy
  next_reset_at: ISODate | null
  last_reset_at: ISODate | null
  status: EntitlementStatus | string
  overrides: EntitlementOverrides
  remark: string
}

export interface TrafficLedger {
  id: number
  at: ISODate
  user_id: ID
  entitlement_id: ID
  node_id: ID
  server_id: ID
  batch_id: string
  kind: string
  raw_up: number
  raw_down: number
  billed_up: number
  billed_down: number
  note: string
  actor_id: ID
  /** Present when queried with group=hour. */
  node_count?: number
  entry_count?: number
}

export interface Subscription extends Base {
  owner_kind: string
  owner_id: ID
  name: string
  template_id: ID | null
  /** config file template by format */
  template_ids: Record<string, string> | null
  entitlement_ids: List<string>
  enabled: boolean
  custom_domain: string
  remark: string
}

export interface SubscriptionToken extends Base {
  subscription_id: ID
  short_code: string | null
  expires_at: ISODate | null
  revoked_at: ISODate | null
  last_access_at: ISODate | null
  access_count: number
  last_ua: string
  last_ip: string
  /** Not part of the model; present when the backend includes the URL. */
  url?: string
  short_url?: string
}

export interface SubscriptionTemplate extends Base {
  name: string
  /** rules: groups / rules / DNS the generator applies; file: a complete client profile */
  kind: 'rules' | 'file' | ''
  /** file templates: clash singbox surge loon quanx */
  format: string
  user_visible: boolean
  /** key of a template bundled with the panel */
  builtin: string
  source_url: string
  /** set when a user uploaded the template for their own subscriptions */
  owner_user_id: ID | null
  client: string
  scope: string
  scope_id: ID | null
  parent_id: ID | null
  groups: List<ProxyGroupSpec>
  rules: List<string>
  rule_sets: List<string>
  dns: JSONObject | null
  override: string
  content: string
  version: number
  is_default: boolean
  remark: string
}

// ---------------------------------------------------------------------------
// Services (internal/model/services.go)
// ---------------------------------------------------------------------------

export interface DNSPolicy extends Base {
  name: string
  scope: string
  scope_id: ID | null
  servers: List<DNSServerSpec>
  rules: List<DNSRuleSpec>
  hosts: Record<string, string[]> | null
  strategy: string
  disable_cache: boolean
  final: string
  enabled: boolean
  remark: string
}

export interface DNSProvider extends Base {
  name: string
  kind: string
  credentials: Record<string, string> | null
  allowed_zones: List<string>
  remark: string
}

export interface Domain extends Base {
  name: string
  provider_id: ID | null
  zone_id: string
  expire_at: ISODate | null
  auto_sync: boolean
  remark: string
}

export interface DNSRecord extends Base {
  domain_id: ID
  name: string
  type: string
  content: string
  ttl: number
  proxied: boolean
  provider_record_id: string
  source: string
  server_id: ID | null
  health_linked: boolean
  status: string
  last_sync_at: ISODate | null
  error: string
}

export interface Certificate extends Base {
  name: string
  domains: List<string>
  source: string
  challenge_type: string
  dns_provider_id: ID | null
  acme_email: string
  ca_url: string
  cert_pem: string
  key_pem: string
  issuer: string
  serial: string
  not_before: ISODate | null
  not_after: ISODate | null
  status: string
  auto_renew: boolean
  renew_before_days: number
  version: number
  last_error: string
  remark: string
}

export interface NginxService extends Base {
  server_id: ID
  name: string
  kind: string
  server_names: List<string>
  listen_port: number
  tls: boolean
  certificate_id: ID | null
  upstreams: List<string>
  path: string
  root: string
  acl: ForwardACL
  extra: JSONObject | null
  enabled: boolean
  version: number
  status: string
  error: string
}

export interface ExternalSubscription extends Base {
  name: string
  url: string
  interval_min: number
  user_agent: string
  filter: GroupFilter
  enabled: boolean
  owner_user_id: ID | null
  last_sync_at: ISODate | null
  last_status: string
  last_error: string
  node_count: number
  remark: string
}

export interface ExternalNode extends Base {
  subscription_id: ID | null
  stable_key: string
  name: string
  protocol: string
  server: string
  port: number
  spec: ProxySpec
  region: string
  country_code: string
  tags: List<string>
  enabled: boolean
  missing: boolean
  owner_user_id: ID | null
  latency_ms: number
  checked_at: ISODate | null
}

export interface RuleSet extends Base {
  name: string
  kind: string
  source: string
  url: string
  format: string
  content?: string
  interval_hours: number
  expected_sha256: string
  sha256: string
  version: number
  entries: number
  size: number
  last_updated_at: ISODate | null
  last_status: string
  last_error: string
  enabled: boolean
  client_url: string
  remark: string
}

// ---------------------------------------------------------------------------
// Ops (internal/model/ops.go)
// ---------------------------------------------------------------------------

export interface SpeedTarget {
  kind: string
  id?: string
  addr?: string
}

export interface SpeedtestTask extends Base {
  name: string
  kind: string
  targets: List<SpeedTarget>
  server_ids: List<string>
  params: JSONObject | null
  schedule: string
  status: string
  created_by: string
  last_run_at: ISODate | null
  finished_at: ISODate | null
}

export interface SpeedtestRunInput {
  kind: string
  targets: { kind: string; id: string }[]
  /** Server ids; "panel" is the panel itself (node tests only). */
  server_ids: string[]
  /** Node tests (kind proxy): mode "latency" | "speed", threads 1 | 8. */
  params?: Record<string, unknown>
}

export interface SpeedtestResult {
  id: number
  task_id: ID
  server_id: ID
  target_kind: string
  target_id: string
  kind: string
  ok: boolean
  latency_ms: number
  jitter_ms: number
  loss_pct: number
  down_bps: number
  up_bps: number
  egress_ip: string
  asn: string
  country: string
  detail: JSONObject | null
  error: string
  at: ISODate
}

export interface AlertRule extends Base {
  name: string
  event: string
  condition: AlertCondition
  severity: string
  channel_ids: List<string>
  cooldown_sec: number
  quiet_start: string
  quiet_end: string
  notify_resolve: boolean
  group_key: string
  template: string
  enabled: boolean
}

export interface AlertEvent extends Base {
  rule_id: ID | null
  event: string
  severity: string
  subject: string
  message: string
  ref_kind: string
  ref_id: ID
  fingerprint: string
  status: string
  fired_at: ISODate
  resolved_at: ISODate | null
  notified_at: ISODate | null
  count: number
}

export interface NotificationChannel extends Base {
  name: string
  kind: string
  config: Record<string, string> | null
  enabled: boolean
  remark: string
}

export interface Announcement extends Base {
  title: string
  content: string
  pinned: boolean
  visible: boolean
  audience: string
  audience_ids: List<string>
  published_at: ISODate | null
  expires_at: ISODate | null
  /** shown in a dialog when a user opens the user center, until read */
  popup?: boolean
  /** user center only: the signed-in user has read it */
  read?: boolean
}

export interface BackupRecord extends Base {
  kind: string
  storage: string
  path: string
  size: number
  sha256: string
  encrypted: boolean
  status: string
  error: string
  created_by: string
  finished_at: ISODate | null
}

export interface ResourceVersion extends Base {
  resource_type: string
  resource_id: ID
  version: number
  data: JSONObject | null
  note: string
  created_by: string
}

// ---------------------------------------------------------------------------
// Capability registry (internal/protocol/registry.go)
// ---------------------------------------------------------------------------

export interface CapFieldSpec {
  name: string
  type: 'string' | 'int' | 'bool' | 'enum' | 'tags' | string
  enum?: string[]
  default?: unknown
  required?: boolean
  cores?: string[]
  help?: string
}

export interface CoreSupport {
  inbound: boolean
  outbound: boolean
  min_version?: string
  transports: string[] | null
  securities: string[] | null
  user_stats: 'yes' | 'build_tag' | 'no' | string
  user_hot_reload: boolean
  user_routing: boolean
  user_speed_limit: boolean
  user_conn_limit: boolean
  device_limit: 'none' | 'observe_ip' | string
  udp: boolean
  mux: boolean
  vision: boolean
  notes?: string
}

export interface ProtocolDef {
  id: string
  name: string
  category: 'core' | 'compat' | 'infra' | string
  recommended: boolean
  discouraged: boolean
  network: 'tcp' | 'udp' | 'both' | string
  auth: string
  requires_tls: boolean
  cores: Record<string, CoreSupport>
  settings: CapFieldSpec[] | null
}

export interface TransportDef {
  id: string
  name: string
  network: string
  cores: string[]
  fields: CapFieldSpec[] | null
}

export interface SecurityDef {
  id: string
  name: string
  cores: string[]
  fields: CapFieldSpec[] | null
}

/** Ready-made inbound for quick node creation; the panel generates port and keys. */
export interface PresetDef {
  id: string
  protocol: string
  transport: string
  security: string
  settings?: JSONObject
  /** transport fields the preset fills (gRPC service name…) */
  transport_settings?: JSONObject
  recommended?: boolean
  /** TLS preset: the certificate comes from POST /inbounds/auto-certificate. */
  certificate?: boolean
}

export interface ProtocolRegistry {
  protocols: ProtocolDef[]
  transports: TransportDef[]
  securities: SecurityDef[]
  ss_methods: string[]
  fingerprints: string[]
  presets?: PresetDef[]
  /** Sites a quick REALITY node borrows its TLS from (host names, port 443). */
  reality_targets?: string[]
}

/** GET /capabilities/clients */
export interface ClientCapability {
  id: string
  name: string
  format: string
  protocols: string[]
  transports: string[]
  reality: boolean
  client_chain: boolean
}

// ---------------------------------------------------------------------------
// Dashboard / realtime / traffic (docs/API.md)
// ---------------------------------------------------------------------------

export interface TopRow {
  id: ID
  name: string
  up: number
  down: number
  billed: number
}

export interface ExpiringItem {
  id: ID
  name: string
  expire_at: ISODate
  kind: string
}

export interface DailyTraffic {
  date: string
  up: number
  down: number
}

/** A server's traffic quota in its current cycle (dashboard). */
export interface ServerQuotaRow {
  id: ID
  name: string
  status: string
  used: number
  /** 0 = unlimited */
  total: number
  cycle_from: ISODate
  cycle_to: ISODate
  /** share of the cycle already passed, 0..1 */
  elapsed: number
  rate_down: number
}

/** GET /user-stats */
export interface UserStats {
  total: number
  multi_plan: number
  active_today: number
  online: number
  online_ids: Record<string, number> | null
  /** user id -> live connections, IPs and speed (online users only) */
  online_users: Record<string, UserOnline> | null
  /** user id -> traffic counted on the servers but not booked yet (only while the overview watches live) */
  pending?: Record<string, { up: number; down: number }> | null
  month_average: number
  over_quota: number
  near_quota: number
  expiring: number
  expired: number
  /** users with a quota by share used: 0–20 20–50 50–80 80–100 over */
  quota_buckets: [number, number, number, number, number]
  daily_active: { date: string; count: number }[]
}

export interface ResourceUsageRow {
  server_id: ID
  name: string
  status: string
  cpu: number
  mem_pct: number
  disk_pct: number
  rx_rate: number
  tx_rate: number
  conns: number
}

export interface DashboardSummary {
  users: { total: number; active: number; disabled: number; banned: number; expired: number; exhausted: number }
  servers: { total: number; online: number; offline: number; pending: number; error: number; maintenance: number }
  nodes: { total: number; available: number; unhealthy: number; maintenance: number }
  chains: { total: number; active: number; failed: number }
  traffic: {
    rate_up: number
    rate_down: number
    today_up: number
    today_down: number
    month_up: number
    month_down: number
    total_up: number
    total_down: number
  }
  top: {
    users: List<TopRow>
    nodes: List<TopRow>
    servers: List<TopRow>
    outbounds: List<TopRow>
    chains: List<TopRow>
  }
  /** Servers, certificates and plans (kind server | certificate | entitlement) ending soon or already ended. */
  expiring: ExpiringItem[] | null
  resources: List<ResourceUsageRow>
  /** Ranking denominators: all traffic of each dimension in the range. */
  top_totals?: Partial<Record<'users' | 'nodes' | 'servers' | 'outbounds' | 'chains', number>>
  /** Last 30 days, oldest first (UTC days). */
  daily?: DailyTraffic[]
  server_quota?: ServerQuotaRow[] | null
  online?: { users: number; devices: number }
  recent_tasks: List<AgentTask>
  recent_events: List<AlertEvent>
}

export interface TopologyNode {
  id: string
  kind: 'server' | 'external' | 'chain_entry' | 'node' | string
  /** kind node: the server it runs on, its protocol and last latency */
  server_id?: string
  protocol?: string
  latency_ms?: number
  name: string
  status: string
  region: string
  cpu: number
  mem_pct: number
  rx_rate: number
  tx_rate: number
}

export interface TopologyEdge {
  id: string
  from: string
  to: string
  kind: 'chain' | 'landing' | 'private_link' | string
  ref_id: string
  healthy: boolean
  latency_ms: number
}

export interface DashboardTopology {
  nodes: List<TopologyNode>
  edges: List<TopologyEdge>
}

export type StreamTopic =
  | 'server.status'
  | 'server.metrics'
  | 'task.progress'
  | 'alert'
  | 'deploy'
  | 'traffic.rate'

export interface StreamEvent<T = JSONObject> {
  topic: StreamTopic | string
  at: ISODate
  data: T
}

export type TrafficDim =
  | 'user'
  | 'node'
  | 'server'
  | 'inbound'
  | 'outbound'
  | 'forward_rule'
  | 'chain'
  | 'iface'
  | 'total'

export interface TrafficPoint {
  ts: ISODate
  up: number
  down: number
  billed: number
}

// ---------------------------------------------------------------------------
// Domain responses (docs/API.md)
// ---------------------------------------------------------------------------

export interface InboundPreview {
  core: string
  config: unknown
}

export interface RealityKeys {
  private_key: string
  public_key: string
  short_id: string
}

export interface OutboundTestResult {
  ok: boolean
  latency_ms: number
  egress_ip: string
  error: string
}

export interface LandingInput {
  entry_server_id: ID
  landing_server_id: ID
  protocol?: string
}

export interface LandingResult {
  outbound: Outbound
  inbound: Inbound
}

export interface NodeShare {
  uri: string
  qr_text: string
  /** Whether an active entitlement of the user covers the node; without one the node refuses the link. */
  granted?: boolean
}

export interface SubNodeInput {
  name: string
  outbound_id?: string
  routing_policy_id?: string
  ratio_up_num?: number
  ratio_up_den?: number
  ratio_down_num?: number
  ratio_down_den?: number
}

export interface NodeRelations {
  server: Server | null
  inbound: Inbound | null
  outbound: Outbound | null
  chain: ForwardChain | null
  parent: Node | null
  children: List<Node>
  groups: List<NodeGroup>
  plans: List<Plan>
  subscriptions_count: number
  users_count: number
}

export interface ExternalImportResult {
  created: number
  updated: number
  errors: List<string>
}

export interface ChainIssue {
  level: 'error' | 'warning'
  code: string
  message: string
  node_id?: string
  edge_id?: string
}

export interface ChainValidation {
  ok: boolean
  issues: List<ChainIssue>
}

export interface ChainHopStatus {
  graph_node_id: string
  server_id: ID
  rule_id: ID
  listen_port: number
  healthy: boolean
  latency_ms: number
  loss_pct: number
  rate_up: number
  rate_down: number
  conns: number
}

/**
 * Live state of one chain edge, aggregated from the target health reported by
 * the agents of the edge's source layer. `availability` is the share of the
 * edge's targets that are healthy right now (0..1); loss is not measured on
 * chain edges, so `loss_pct` is null. Null means "no data".
 */
export interface ChainEdgeStatus {
  edge_id: string
  active: boolean
  latency_ms: number | null
  loss_pct: number | null
  availability: number | null
  healthy_targets?: number
  reported_targets?: number
}

export interface ChainStatus {
  status: string
  deployment: Deployment | null
  hops: List<ChainHopStatus>
  edges: List<ChainEdgeStatus>
}

export interface RoutingIssue {
  rule_id: ID
  kind: 'shadowed' | 'conflict' | 'invalid' | 'loop' | string
  message: string
  other_rule_id?: ID
}

export interface RoutingAnalysis {
  issues: List<RoutingIssue>
}

export interface SimulateInput {
  server_id?: string
  inbound_id?: string
  node_id?: string
  user_id?: string
  domain?: string
  ip?: string
  port?: number
  network?: string
  protocol?: string
}

export interface SimulateTraceStep {
  policy_id: ID
  rule_id: ID
  rule_name: string
  matched: boolean
  reason: string
}

export interface SimulateResult {
  action: RouteAction
  matched: { policy_id: ID; rule_id: ID; rule_name: string } | null
  trace: List<SimulateTraceStep>
}

export interface EntitlementInput {
  plan_id: ID
  starts_at?: ISODate
  priority?: number
}

export interface UserNodeCredential {
  node: Node
  identity: string
  share_uri: string
}

export interface SubscriptionPreview {
  content_type: string
  body: string
  filtered: List<{ node: Pick<Node, 'id' | 'name'> & Partial<Node>; reason: string }>
}

export interface SubscriptionTokenIssued {
  token: string
  url: string
  short_url: string
}

export interface TemplateRenderInput {
  format: string
  user_id?: string
}

export interface TemplateRenderResult {
  body: string
}

/** GET /logs — in-memory ring buffer entry. Shape is not fixed by API.md. */
export interface PanelLogEntry {
  time?: ISODate
  at?: ISODate
  level?: string
  msg?: string
  message?: string
  attrs?: JSONObject
  [key: string]: unknown
}

/** Latest upstream release of a proxy core (internal/update), or the lookup error. */
export interface CoreRelease {
  latest?: string
  published_at?: ISODate
  notes?: string
  error?: string
}

/** One server row of GET /updates; installed core versions appear as `<kind>: version`. */
export interface UpdatesServerRow {
  server_id: ID
  name: string
  status: string
  agent_version: string
  pinned?: { kind: string; version: string }[] | null
  [coreKind: string]: unknown
}

/** GET /updates (internal/update; not fixed by API.md). */
export interface UpdatesInfo {
  panel?: { current?: string; commit?: string; built?: string; latest?: string; release_notes?: string; checked_at?: ISODate | null }
  /** Keyed by core kind (xray, sing-box). */
  cores?: Record<string, CoreRelease> | null
  servers?: UpdatesServerRow[] | null
  /** Agent binaries available for distribution: arch → SHA-256. */
  agent_binaries?: Record<string, string> | null
  /** The latest agent upgrade across servers (one first, then the rest). */
  rollout?: AgentRollout | null
}

/** An agent upgrade: the first server, verified, then all the others. */
export interface AgentRollout {
  id: string
  first: ID
  first_name: string
  first_task: ID
  rest: ID[] | null
  rest_tasks?: ID[] | null
  state: 'first' | 'verifying' | 'rest' | 'done' | 'failed'
  error?: string
  failed?: number
  started: ISODate
  healthy_since?: ISODate | null
}

// ---------------------------------------------------------------------------
// User center (/api/v1/user)
// ---------------------------------------------------------------------------

/** GET /user/me, login. */
export interface UserSelf {
  id: ID
  created_at: ISODate
  username: string
  email: string | null
  status: string
  telegram_id: number | null
  last_login_at: ISODate | null
  last_active_at: ISODate | null
  banned_reason: string
  avatar_version?: number
}

export interface UserMe {
  user: UserSelf
  csrf_token: string
  /** Traffic monitoring is on for a server where this user's nodes land. */
  traffic_monitor?: boolean
}

export interface UserLoginInput {
  captcha_token?: string
  username: string
  password: string
}

export interface UserRegisterInput {
  username: string
  password: string
  email?: string
  invite_code?: string
}

/** GET /user/entitlements. */
export interface UserEntitlementView {
  id: ID
  plan_id: ID
  plan_name: string
  status: string
  /** Active, started, not expired and not exhausted. */
  usable?: boolean
  priority: number
  traffic_limit: number
  unlimited: boolean
  used_up: number
  used_down: number
  /** Remaining billed bytes; -1 when unlimited. */
  remaining?: number
  starts_at: ISODate
  expires_at: ISODate | null
  reset: { kind: string; day?: number; weekday?: number; interval_days?: number } | null
  next_reset_at: ISODate | null
}

export interface UserNodeView {
  id: ID
  name: string
  region: string
  country_code: string
  protocol: string
  health: string
  latency_ms: number
  tags: List<string>
  maintenance: boolean
  type?: string
}

/** Subscription client descriptor (internal/subscription/format.Client, subset). */
export interface SubscriptionClient {
  id: string
  name: string
  format: string
  generator?: string
  protocols?: string[] | null
  reality?: boolean
  chain?: string
}

export interface UserSubscriptionView {
  id: ID
  name: string
  url: string
  /** auto, one entry per client id, and short when a short code exists. */
  urls: Record<string, string> | null
  short_url: string
  clients?: SubscriptionClient[] | null
  /** chosen config file template by format */
  template_ids?: Record<string, string> | null
  /** whether the subscription has a custom config override */
  own_config?: boolean
  /** how many subscriptions the user may keep */
  max?: number
  created_at?: string
  /** admin views only */
  enabled?: boolean
}

export interface TelegramBindCode {
  code: string
  /** "/start CODE": what to send to the bot */
  command: string
  bot_name: string
  /** t.me link that opens the bot and sends the command ("" until the bot's name is known) */
  link: string
  expires_at: ISODate
}

/** GET /user/permissions — union of active plans' self-service rights and used quota. */
export interface UserSelfPermissions {
  dedicated_exit: boolean
  chain_use: boolean
  self_forward_quota: number
  self_route_node_quota: number
  external_import_quota: number
  used_forwards: number
  used_exits: number
  used_external: number
}

/** GET /user/forward-servers: servers offering self-service forwards. */
export interface UserForwardServer {
  id: ID
  name: string
  region: string
  country_code: string
}

/** GET /user/forward-rules row: the rule plus how to reach it. */
export interface UserForwardRule extends ForwardRule {
  server_name?: string
  /** Client-facing address of the entry server ("" when unknown). */
  connect_host?: string
}

/** POST /user/forward-rules */
export interface UserForwardInput {
  name: string
  server_id: string
  node_id: string
  protocol: string
}

/** POST /user/exit-bindings */
export interface UserExitInput {
  name: string
  external_node_id: string
  scope: 'all' | 'match'
  match: RouteMatch
}
