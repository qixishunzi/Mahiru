<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NModal } from 'naive-ui'
import { Upload } from '@lucide/vue'
import type { ChainGraph } from '@/api/types'
import { readFileText } from '@/utils/browser'
import { reportError } from '@/services/feedback'
import { parseGraphJson } from './chainModel'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; apply: [ChainGraph] }>()
const { t } = useI18n()

const text = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

watch(
  () => props.show,
  (s) => {
    if (s) text.value = ''
  },
)

const parsed = computed(() => (text.value.trim() ? parseGraphJson(text.value) : null))
const message = computed(() => {
  const p = parsed.value
  if (!p) return ''
  if (p.graph) return t('chain.io.summary', { nodes: p.graph.nodes.length, edges: p.graph.edges.length })
  if (p.error === 'json') return `${t('chain.io.errors.json')}: ${p.detail ?? ''}`
  if (p.error === 'kind') return t('chain.io.errors.kind', { id: p.detail ?? '' })
  if (p.error === 'duplicate') return t('chain.io.errors.duplicate', { id: p.detail ?? '' })
  return t('chain.io.errors.shape')
})

async function onFile(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  try {
    text.value = await readFileText(f)
  } catch (err) {
    reportError(err)
  } finally {
    if (fileInput.value) fileInput.value.value = ''
  }
}

function apply() {
  const g = parsed.value?.graph
  if (!g) return
  emit('apply', g)
  emit('update:show', false)
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('chain.io.importTitle')"
    style="width: min(640px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <input ref="fileInput" type="file" accept="application/json,.json" class="hidden" @change="onFile" />
    <NButton size="small" secondary class="mb-2" @click="fileInput?.click()">
      <template #icon><Upload :size="14" /></template>
      {{ t('chain.io.chooseFile') }}
    </NButton>
    <NInput
      v-model:value="text"
      type="textarea"
      class="mono"
      :rows="12"
      placeholder="{&quot;nodes&quot;: [], &quot;edges&quot;: [], &quot;options&quot;: {}}"
      :input-props="{ spellcheck: false }"
    />
    <div class="mt-2 min-h-[18px] text-[12px]" :class="parsed?.graph ? 'text-ink-2' : 'text-bad'">{{ message }}</div>
    <div class="mt-3 flex justify-end gap-2">
      <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
      <NButton type="primary" :disabled="!parsed?.graph" @click="apply">{{ t('chain.io.apply') }}</NButton>
    </div>
  </NModal>
</template>
