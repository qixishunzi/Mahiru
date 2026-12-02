<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton, NInput, NSelect } from 'naive-ui'
import { Play } from '@lucide/vue'
import type { FileFormatInfo, TemplatePreview, TemplatePreviewInput } from '@/api/templates'
import { reportError } from '@/services/feedback'
import CodeBlock from '@/components/common/CodeBlock.vue'
import FieldLabel from '@/components/common/FieldLabel.vue'

// A config file template: the profile on the left, the subscription it
// produces (with the viewer's nodes) on the right.
const props = withDefaults(
  defineProps<{
    content: string
    format: string
    formats: FileFormatInfo[]
    preview: (input: TemplatePreviewInput) => Promise<TemplatePreview>
    readonly?: boolean
  }>(),
  { readonly: false },
)
const emit = defineEmits<{ 'update:content': [string] }>()
const { t } = useI18n()

const clients = computed(() => props.formats.find((f) => f.format === props.format)?.clients ?? [])
const client = ref('')
watch(
  clients,
  (list) => {
    if (!list.includes(client.value)) client.value = list[0] ?? ''
  },
  { immediate: true },
)

const result = ref<TemplatePreview | null>(null)
const running = ref(false)
async function run() {
  if (running.value) return
  running.value = true
  try {
    result.value = await props.preview({ format: props.format, client: client.value, content: props.content })
  } catch (e) {
    result.value = null
    reportError(e)
  } finally {
    running.value = false
  }
}
</script>

<template>
  <div class="grid grid-cols-1 gap-3 lg:grid-cols-2">
    <div class="flex min-w-0 flex-col gap-1.5">
      <div class="flex h-7 items-center text-[13px] font-medium text-ink">
        <FieldLabel :text="t('ftpl.content')" :help="t('ftpl.formatHelp')" />
      </div>
      <NInput
        type="textarea"
        class="mono text-[12.5px]"
        :value="content"
        :readonly="readonly"
        :autosize="false"
        :input-props="{ spellcheck: false, wrap: 'off' }"
        style="height: 62vh; min-height: 320px"
        @update:value="(v: string) => emit('update:content', v)"
      />
    </div>
    <div class="flex min-w-0 flex-col gap-1.5">
      <div class="flex h-7 items-center gap-2">
        <NSelect v-model:value="client" size="small" class="!w-40" :options="clients.map((c) => ({ label: c, value: c }))" />
        <NButton size="small" type="primary" secondary :loading="running" :disabled="!content.trim()" @click="run">
          <template #icon><Play :size="14" /></template>
          {{ t('ftpl.preview') }}
        </NButton>
        <span v-if="result" class="text-[12px] text-ink-3">{{ t('ftpl.nodes', { n: result.nodes }) }}</span>
      </div>
      <NAlert v-if="result?.warnings?.length" type="warning" :show-icon="false" class="text-[12px]">
        <div v-for="w in result.warnings" :key="w">{{ w }}</div>
      </NAlert>
      <NAlert v-if="result?.filtered?.length" type="default" :show-icon="false" class="text-[12px]" :title="t('ftpl.filtered')">
        <div v-for="f in result.filtered" :key="f.node">{{ f.node }}：{{ f.reason }}</div>
      </NAlert>
      <CodeBlock v-if="result" :code="result.body" max-height="62vh" />
      <div v-else class="flex min-h-[320px] flex-1 items-center justify-center rounded-md border border-dashed border-line text-[12.5px] text-ink-3">
        {{ t('ftpl.preview') }}
      </div>
    </div>
  </div>
</template>
