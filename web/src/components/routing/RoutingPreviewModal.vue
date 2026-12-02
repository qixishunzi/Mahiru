<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NFormItem, NModal, NTabPane, NTabs } from 'naive-ui'
import { routingApi } from '@/api/routing'
import { enumLabel } from '@/utils/labels'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import RouteMatchChips from './RouteMatchChips.vue'
import { parseRoutingPreview } from './routingModel'

defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; focus: [policyId: string, ruleId: string] }>()
const { t, te } = useI18n()
const kindLabel = (k: string) => (te(`route.issueKind.${k}`) ? t(`route.issueKind.${k}`) : k)

const serverId = ref<string | null>(null)
const loading = ref(false)
const error = shallowRef<unknown>(null)
const data = shallowRef<unknown>(undefined)
const hint = ref('')
const model = computed(() => parseRoutingPreview(data.value))

async function load() {
  hint.value = ''
  if (!serverId.value) {
    hint.value = t('route.previewNeedServer')
    return
  }
  loading.value = true
  error.value = null
  try {
    data.value = await routingApi.preview(serverId.value)
  } catch (e) {
    data.value = undefined
    error.value = e
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('route.preview')"
    style="width: min(960px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <div class="grid grid-cols-1 items-end gap-x-3 sm:grid-cols-[1fr_auto]">
      <NFormItem :label="t('route.previewServer')" :show-feedback="false" class="mb-3">
        <RefSelect resource="servers" :model-value="serverId" @update:model-value="(v) => (serverId = (v as string | null) ?? null)" />
      </NFormItem>
      <NButton type="primary" class="mb-3" :loading="loading" @click="load">{{ t('route.previewLoad') }}</NButton>
    </div>
    <div v-if="hint" class="mb-2 text-[12.5px] text-bad">{{ hint }}</div>
    <AsyncState :loading="loading" :error="error" path="/api/v1/admin/routing/preview" compact @retry="load">
      <NTabs v-if="data !== undefined" type="line" size="small" animated>
        <NTabPane v-if="model" name="table" :tab="t('route.previewTable')">
          <div v-if="model.issues.length" class="mb-3 flex flex-col gap-1">
            <div v-for="(iss, k) in model.issues" :key="k" class="rounded-md bg-warn-soft px-2.5 py-1.5 text-[12px]">
              <span class="font-medium">{{ kindLabel(iss.kind) }}</span> · {{ iss.message }}
            </div>
          </div>
          <div class="overflow-x-auto">
            <table class="w-full min-w-[720px] border-collapse text-[12.5px]">
              <thead>
                <tr class="text-left text-ink-3">
                  <th class="w-10 border-b border-line px-2 py-1.5 text-right font-medium">#</th>
                  <th class="border-b border-line px-2 py-1.5 font-medium">{{ t('route.previewOrigin') }}</th>
                  <th class="border-b border-line px-2 py-1.5 font-medium">{{ t('route.matchTitle') }}</th>
                  <th class="border-b border-line px-2 py-1.5 font-medium">{{ t('route.previewTarget') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in model.rows" :key="r.index" class="align-top">
                  <td class="num border-b border-line px-2 py-1.5 text-right text-ink-3">{{ r.index + 1 }}</td>
                  <td class="border-b border-line px-2 py-1.5">
                    <a
                      v-if="r.origin.policy_id && r.origin.rule_id"
                      href="#"
                      class="m-link"
                      @click.prevent="emit('focus', r.origin.policy_id!, r.origin.rule_id!)"
                    >
                      {{ r.origin.name || r.origin.rule_id }}
                    </a>
                    <span v-else>{{ r.origin.name || '—' }}</span>
                    <div class="text-[11px] text-ink-3">
                      {{ r.origin.scope ? enumLabel(r.origin.scope) : '' }}
                      <template v-if="r.identities"> · {{ t('route.previewIdentities', { n: r.identities }) }}</template>
                    </div>
                  </td>
                  <td class="border-b border-line px-2 py-1.5"><RouteMatchChips :match="r.match" :max="5" /></td>
                  <td class="mono border-b border-line px-2 py-1.5" :class="r.block ? 'text-bad' : 'text-ink'">
                    {{ r.block ? t('route.action.block') : r.target || '—' }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="mt-3 text-[12.5px] text-ink-2">
            {{ t('route.previewFinal') }}: <span class="mono">{{ model.final || '—' }}</span>
          </div>
        </NTabPane>
        <NTabPane name="raw" :tab="t('route.previewRaw')">
          <CodeBlock :code="data" max-height="520px" />
        </NTabPane>
      </NTabs>
    </AsyncState>
  </NModal>
</template>
