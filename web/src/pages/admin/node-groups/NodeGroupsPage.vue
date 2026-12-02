<script setup lang="ts">
import { computed, h, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { ListTree } from '@lucide/vue'
import type { GroupFilter, Node, NodeGroup, ResourceRow } from '@/api/types'
import { networkApi } from '@/api/network'
import { enumLabel } from '@/utils/labels'
import { formatLatency } from '@/utils/format'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import GroupFilterEditor from '@/components/network/GroupFilterEditor.vue'
import { countryFlag } from '@/components/network/display'
import type { FormFieldContext, ResourceOverrides } from '@/components/resource/types'
import AppDialog from '@/components/common/AppDialog.vue'

const { t } = useI18n()
const asGroup = (r: ResourceRow) => r as unknown as NodeGroup
const kindOf = (c: FormFieldContext) => String(c.model.kind ?? 'static')

// --- resolved members (static list or evaluated dynamic filter) ---------------
const membersShow = ref(false)
const group = shallowRef<NodeGroup | null>(null)
const members = shallowRef<Node[] | null>(null)
const membersError = shallowRef<unknown>(null)
const membersLoading = ref(false)

async function showMembers(row: ResourceRow) {
  group.value = asGroup(row)
  members.value = null
  membersError.value = null
  membersShow.value = true
  membersLoading.value = true
  try {
    members.value = (await networkApi.groupMembers(row.id)) ?? []
  } catch (e) {
    membersError.value = e
  } finally {
    membersLoading.value = false
  }
}

function filterSummary(f: GroupFilter | null | undefined): string {
  if (!f) return ''
  const parts: string[] = []
  if (f.name_regex) parts.push(`/${f.name_regex}/`)
  if (f.regions?.length) parts.push(f.regions.join(', '))
  if (f.protocols?.length) parts.push(f.protocols.join(', '))
  if (f.tags?.length) parts.push(f.tags.map((x) => `#${x}`).join(' '))
  if (f.types?.length) parts.push(f.types.map((x) => enumLabel(x)).join(', '))
  if (f.server_ids?.length) parts.push(t('ngrp.servers', { n: f.server_ids.length }))
  if (f.healthy === true) parts.push(t('ngrp.onlyHealthy'))
  if (f.enabled === true) parts.push(t('ngrp.onlyEnabled'))
  return parts.join(' · ')
}

const overrides = computed<ResourceOverrides>(() => ({
  defaults: () => ({ kind: 'static', purpose: 'node', members: [], filter: {} }),
  columns: {
    kind: { width: 100, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.kind ?? 'static'))) },
    purpose: { width: 100, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.purpose ?? 'node'))) },
  },
  extraColumns: [
    {
      key: 'members_summary',
      title: t('ngrp.membersCol'),
      after: 'purpose',
      render: (row) => {
        const g = asGroup(row)
        if (g.kind === 'dynamic') {
          const s = filterSummary(g.filter)
          return h('span', { class: 'block max-w-[360px] truncate text-[12.5px] text-ink-2', title: s }, s || t('ngrp.matchAll'))
        }
        return h('span', { class: 'num' }, t('ngrp.memberCount', { n: g.members?.length ?? 0 }))
      },
    },
  ],
  form: {
    kind: { help: t('ngrp.kindHint') },
    purpose: { help: t('ngrp.purposeHint') },
    members: { hidden: (c) => kindOf(c) !== 'static' },
    filter: {
      hidden: (c) => kindOf(c) !== 'dynamic',
      label: t('ngrp.filter'),
      render: (c) =>
        h(GroupFilterEditor, {
          modelValue: (c.model.filter as GroupFilter | null) ?? null,
          'onUpdate:modelValue': (v: GroupFilter) => {
            c.model.filter = v
          },
        }),
    },
  },
  rowActions: [{ key: 'members', label: t('ngrp.preview'), icon: ListTree, handler: (row) => showMembers(row) }],
}))
</script>

<template>
  <div>
    <ResourcePage resource="node-groups" :title="t('nav.items.nodeGroups')" :overrides="overrides" />
    <AppDialog v-model:show="membersShow" :width="480" :title="t('ngrp.previewTitle', { name: group?.name ?? '' })">
        <AsyncState
          :loading="membersLoading"
          :error="membersError"
          :empty="!!members && !members.length"
          :empty-title="t('ngrp.noMembers')"
          empty-hint=""
          :path="`/api/v1/admin/node-groups/${group?.id ?? '{id}'}/members`"
          compact
          @retry="group && showMembers(group as unknown as ResourceRow)"
        >
          <div v-if="members" class="flex flex-col">
            <div class="mb-2 text-[12.5px] text-ink-3">{{ t('ngrp.memberCount', { n: members.length }) }}</div>
            <div
              v-for="n in members"
              :key="n.id"
              class="flex items-center justify-between gap-3 border-b border-line py-2 text-[13px] last:border-b-0"
            >
              <div class="min-w-0">
                <RefLink :id="n.id" resource="nodes" :label="n.name" />
                <div class="text-[11.5px] text-ink-3">
                  {{ enumLabel(n.type) }}<template v-if="n.region"> · {{ countryFlag(n.country_code) }} {{ n.region }}</template>
                </div>
              </div>
              <div class="flex flex-none items-center gap-2">
                <span class="num text-[12px] text-ink-3">{{ n.latency_ms ? formatLatency(n.latency_ms) : '' }}</span>
                <StatusTag :value="n.health || 'unknown'" />
              </div>
            </div>
          </div>
        </AsyncState>
      </AppDialog>
  </div>
</template>
