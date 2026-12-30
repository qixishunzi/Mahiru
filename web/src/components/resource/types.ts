import type { Component, VNodeChild } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import type { MetaField, ResourceMeta, ResourceRow } from '@/api/types'

export type FormMode = 'create' | 'edit'
export type FormModel = Record<string, unknown>

/** Context handed to overrides so specialized pages can drive the generic page. */
export interface ResourcePageContext {
  meta: ResourceMeta
  reload: () => Promise<void>
  openCreate: (defaults?: FormModel) => void
  openEdit: (row: ResourceRow) => void
  selected: () => ResourceRow[]
  clearSelection: () => void
}

export interface RowAction {
  key: string
  label: string
  icon?: Component
  danger?: boolean
  /** Required permission (e.g. "servers:exec_task"). */
  perm?: string
  show?: (row: ResourceRow) => boolean
  handler: (row: ResourceRow, ctx: ResourcePageContext) => unknown
}

export interface ToolbarAction {
  key: string
  label: string
  icon?: Component
  perm?: string
  primary?: boolean
  handler: (ctx: ResourcePageContext) => unknown
}

/** Labels / payloads for custom batch actions declared by the meta. */
export interface BatchActionDef {
  key: string
  label: string
  danger?: boolean
  /** Confirmation text; no confirmation when omitted. */
  confirm?: string
  /** Builds the payload (may open a prompt); return undefined to cancel. */
  payload?: (rows: ResourceRow[]) => unknown | Promise<unknown>
}

export interface ColumnOverride {
  /** Convert a displayed filter value to the API value without changing the input. */
  filterValue?: (value: string) => string
  title?: string
  width?: number
  minWidth?: number
  hidden?: boolean
  render?: (row: ResourceRow) => VNodeChild
}

export interface ExtraColumn {
  key: string
  title: string
  width?: number
  minWidth?: number
  /** Insert after this field (default: before the actions column). */
  after?: string
  render: (row: ResourceRow) => VNodeChild
}

export interface FormFieldContext {
  model: FormModel
  field: MetaField
  mode: FormMode
  row: ResourceRow | null
}

export interface FormFieldOverride {
  hidden?: boolean | ((ctx: FormFieldContext) => boolean)
  label?: string
  help?: string
  /** Custom input; must write into ctx.model[field.name]. */
  render?: (ctx: FormFieldContext) => VNodeChild
  /** A custom input that is short: it shares a row with its neighbour (custom inputs take a full row otherwise). */
  half?: boolean
  /** Replaces enum options. */
  options?: { label: string; value: string }[]
  /** Fixed filters for ref/refs selects (may depend on the model). */
  refFilters?: (model: FormModel) => Record<string, string | undefined>
}

export interface ResourceOverrides {
  columns?: Record<string, ColumnOverride>
  extraColumns?: ExtraColumn[]
  /** Order of the form fields (listed ones first, in this order); short neighbours share a row. */
  formOrder?: string[]
  /** Explicit list (and order) of list columns by field name. */
  columnOrder?: string[]
  rowActions?: RowAction[]
  toolbarActions?: ToolbarAction[]
  batchActions?: BatchActionDef[]
  form?: Record<string, FormFieldOverride>
  /** Extra form fields not declared by the meta (rendered after the generated ones). */
  formExtra?: (ctx: { model: FormModel; mode: FormMode; row: ResourceRow | null }) => VNodeChild
  /** Replaces the create drawer (e.g. navigate to a wizard). */
  create?: (ctx: ResourcePageContext) => void
  /** Replaces the edit drawer; returning false falls back to it for that row. */
  edit?: (row: ResourceRow, ctx: ResourcePageContext) => void | boolean
  /** Final payload transformation before POST / PATCH. */
  transform?: (payload: FormModel, mode: FormMode, row: ResourceRow | null) => FormModel
  /** Called after ResourceForm successfully saves a row. */
  afterSave?: (row: ResourceRow, mode: FormMode) => void | Promise<void>
  defaults?: () => FormModel
  /** Field used as the row label (default name/username/title). */
  titleField?: string
  /** Link target of the title column (default: open the edit drawer). */
  rowLink?: (row: ResourceRow) => RouteLocationRaw | null
  canCreate?: boolean
  canEdit?: boolean
  canDelete?: boolean
  /** Hide the search box / filters. */
  hideSearch?: boolean
  /** Taller rows (lists people scan, like nodes). */
  roomy?: boolean
  hideFilters?: string[]
  /** Drawer width in px (desktop). */
  drawerWidth?: number
  /**
   * Card for one row: the page then offers a card / list switch (remembered
   * per resource) and shows a grid of these cards in card view. Search,
   * filters and paging are shared with the list.
   */
  card?: (row: ResourceRow) => VNodeChild
  /** View when the admin has not chosen one yet (default list). */
  defaultView?: 'card' | 'list'
}
