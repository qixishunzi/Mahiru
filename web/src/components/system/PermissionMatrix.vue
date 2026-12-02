<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NSwitch, NTag, NTooltip } from 'naive-ui'
import type { PermissionCatalog } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { tOr } from '@/i18n'
import {
  fromMatrix,
  matrixSummary,
  requiredFor,
  specialImplied,
  toMatrix,
  type PermLevel,
  type PermMatrix,
} from './permMatrix'

// Role permissions / token scopes as a resource × level matrix. Cells the
// signed-in administrator does not hold are disabled: the backend refuses to
// grant permissions the granter lacks.

const props = withDefaults(
  defineProps<{
    modelValue: string[] | null | undefined
    catalog: PermissionCatalog
    disabled?: boolean
    /** Offer the "*" super permission. */
    allowSuper?: boolean
    /** Offer the "x:*" level. */
    allowAll?: boolean
  }>(),
  { disabled: false, allowSuper: true, allowAll: true },
)
const emit = defineEmits<{ 'update:modelValue': [string[]] }>()
const { t } = useI18n()
const auth = useAuthStore()

// Resource → sidebar section, so the matrix reads like the sidebar.
const GROUPS: [string, string[]][] = [
  ['overview', ['dashboard', 'traffic']],
  ['servers', ['servers', 'cores']],
  ['nodes', ['nodes', 'inbounds', 'node_groups', 'outbounds', 'external', 'speedtests']],
  ['forward', ['forwards', 'chains', 'private_links', 'wireguard']],
  ['routing', ['routing', 'user_exits', 'lb_policies', 'dns', 'rule_sets']],
  ['users', ['users']],
  ['plans', ['plans']],
  ['subscriptions', ['subscriptions', 'sub_templates']],
  ['certificates', ['certificates', 'domains', 'nginx']],
  ['system', ['settings', 'admins', 'roles', 'api_tokens', 'alerts', 'notifications', 'announcements', 'backups', 'updates', 'logs', 'audit', 'tasks']],
]

const matrix = computed<PermMatrix>(() => toMatrix(props.modelValue, props.catalog.resources, props.catalog.special))

const groups = computed(() => {
  const known = new Set(props.catalog.resources)
  const used = new Set<string>()
  const out: { key: string; label: string; resources: string[] }[] = []
  for (const [key, list] of GROUPS) {
    const resources = list.filter((r) => known.has(r))
    resources.forEach((r) => used.add(r))
    if (resources.length) out.push({ key, label: t(`nav.sections.${key}`), resources })
  }
  const rest = props.catalog.resources.filter((r) => !used.has(r))
  if (rest.length) out.push({ key: 'other', label: t('adm.otherGroup'), resources: rest })
  return out
})

const levels = computed<PermLevel[]>(() => (props.allowAll ? ['none', 'read', 'write', 'all'] : ['none', 'read', 'write']))
const isSuper = computed(() => props.allowSuper && matrix.value.superuser)
const summary = computed(() => matrixSummary(matrix.value))

function emitMatrix(m: PermMatrix) {
  emit('update:modelValue', fromMatrix(m, props.catalog.resources, props.catalog.special))
}

function canGrant(perm: string | null): boolean {
  return !perm || auth.can(perm)
}

function cellDisabled(res: string, level: PermLevel): boolean {
  if (props.disabled || isSuper.value) return true
  if (matrix.value.levels[res] === level) return false
  return !canGrant(requiredFor(res, level))
}

function setLevel(res: string, level: PermLevel) {
  if (cellDisabled(res, level)) return
  const m = toMatrix(props.modelValue, props.catalog.resources, props.catalog.special)
  m.levels[res] = level
  emitMatrix(m)
}

function setSpecial(perm: string, on: boolean) {
  const m = toMatrix(props.modelValue, props.catalog.resources, props.catalog.special)
  m.special[perm] = on
  emitMatrix(m)
}

function setSuper(on: boolean) {
  const m = toMatrix(props.modelValue, props.catalog.resources, props.catalog.special)
  m.superuser = on
  emitMatrix(m)
}

/** Applies `level` to every resource where the current admin may grant it. */
function bulk(level: PermLevel) {
  const m = toMatrix(props.modelValue, props.catalog.resources, props.catalog.special)
  for (const r of props.catalog.resources) {
    if (level === 'none' || canGrant(requiredFor(r, level))) m.levels[r] = level
  }
  if (level === 'none') for (const p of props.catalog.special) m.special[p] = false
  emitMatrix(m)
}

const resLabel = (r: string) => tOr(`adm.res.${r}`, r)
const specialLabel = (p: string) => tOr(`adm.special.${p.replace(/[^a-z0-9]+/gi, '_')}`, p)
const levelLabel = (l: PermLevel) => t(`adm.level.${l}`)
</script>

<template>
  <div class="flex w-full flex-col gap-3">
    <div v-if="allowSuper" class="flex items-start justify-between gap-3 rounded-md border border-line bg-surface-2 px-3 py-2.5">
      <div class="min-w-0">
        <div class="text-[13px] font-medium text-ink">{{ t('adm.superuser') }}</div>
      </div>
      <NTooltip :disabled="auth.isSuper">
        <template #trigger>
          <NSwitch :value="isSuper" :disabled="disabled || !auth.isSuper" @update:value="setSuper" />
        </template>
        {{ t('adm.cannotGrant') }}
      </NTooltip>
    </div>

    <template v-if="!isSuper">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="num text-[12px] text-ink-3">
          {{ t('adm.summary', { read: summary.read, write: summary.write, all: summary.all, special: summary.special }) }}
        </span>
        <div v-if="!disabled" class="flex items-center gap-1">
          <NButton size="tiny" quaternary @click="bulk('read')">{{ t('adm.bulkRead') }}</NButton>
          <NButton size="tiny" quaternary @click="bulk('none')">{{ t('adm.bulkClear') }}</NButton>
        </div>
      </div>

      <div v-for="g in groups" :key="g.key" class="flex flex-col">
        <div class="m-eyebrow mb-1">{{ g.label }}</div>
        <div class="overflow-hidden rounded-md border border-line">
          <div
            v-for="(r, i) in g.resources"
            :key="r"
            class="flex items-center justify-between gap-3 px-3 py-1.5"
            :class="i > 0 ? 'border-t border-line' : ''"
          >
            <div class="min-w-0">
              <div class="truncate text-[13px] text-ink">{{ resLabel(r) }}</div>
              <div class="mono truncate text-[10.5px] text-ink-3">{{ r }}</div>
            </div>
            <div class="m-seg flex-none" role="radiogroup" :aria-label="resLabel(r)">
              <button
                v-for="l in levels"
                :key="l"
                type="button"
                role="radio"
                :aria-checked="matrix.levels[r] === l"
                :disabled="cellDisabled(r, l)"
                :title="cellDisabled(r, l) && !disabled && !isSuper ? t('adm.cannotGrant') : undefined"
                class="m-seg__btn"
                :class="matrix.levels[r] === l ? (l === 'none' ? 'm-seg__btn--none' : 'm-seg__btn--on') : ''"
                @click="setLevel(r, l)"
              >
                {{ levelLabel(l) }}
              </button>
            </div>
          </div>
        </div>
      </div>

      <div v-if="catalog.special.length" class="flex flex-col">
        <div class="m-eyebrow mb-1">{{ t('adm.specialTitle') }}</div>
        <div class="overflow-hidden rounded-md border border-line">
          <div
            v-for="(p, i) in catalog.special"
            :key="p"
            class="flex items-center justify-between gap-3 px-3 py-2"
            :class="i > 0 ? 'border-t border-line' : ''"
          >
            <div class="min-w-0">
              <div class="truncate text-[13px] text-ink">{{ specialLabel(p) }}</div>
              <div class="mono truncate text-[10.5px] text-ink-3">
                {{ p }}<template v-if="specialImplied(matrix, p)"> · {{ t('adm.impliedByAll') }}</template>
              </div>
            </div>
            <NSwitch
              size="small"
              :value="matrix.special[p] || specialImplied(matrix, p)"
              :disabled="disabled || specialImplied(matrix, p) || (!matrix.special[p] && !canGrant(p))"
              @update:value="(v: boolean) => setSpecial(p, v)"
            />
          </div>
        </div>
      </div>

      <div v-if="matrix.extra.length" class="flex flex-col gap-1">
        <div class="m-eyebrow">{{ t('adm.extraPerms') }}</div>
        <div class="flex flex-wrap gap-1">
          <NTag v-for="p in matrix.extra" :key="p" size="small" :bordered="false" class="mono">{{ p }}</NTag>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.m-seg {
  display: inline-flex;
  padding: 2px;
  border: 1px solid var(--m-border);
  border-radius: 6px;
  background: var(--m-surface);
}
.m-seg__btn {
  height: 24px;
  padding: 0 9px;
  border-radius: 4px;
  font-size: 12px;
  color: var(--m-text-2);
  white-space: nowrap;
  transition: background-color 0.12s ease, color 0.12s ease;
}
.m-seg__btn:hover:not(:disabled) {
  color: var(--m-text);
}
.m-seg__btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.m-seg__btn--on {
  background: var(--m-brand-soft);
  color: var(--m-brand-ink);
  font-weight: 500;
}
.m-seg__btn--none {
  background: var(--m-surface-2);
  color: var(--m-text);
}
@media (max-width: 480px) {
  .m-seg__btn {
    padding: 0 6px;
  }
}
</style>
