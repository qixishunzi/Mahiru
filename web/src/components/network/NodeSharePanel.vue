<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NFormItem, NQrCode, NSpin } from 'naive-ui'
import type { Node, NodeShare } from '@/api/types'
import { networkApi } from '@/api/network'
import { errorMessage } from '@/utils/labels'
import RefSelect from '@/components/resource/RefSelect.vue'
import CopyText from '@/components/common/CopyText.vue'

// Share link + QR code of a node for one user (GET /nodes/{id}/share?user_id=,
// permission users:credentials). The user's credential on the node is created
// by the server when missing.

const props = defineProps<{ node: Node | null }>()
const { t } = useI18n()

const userId = ref<string | null>(null)
const loading = ref(false)
const error = ref('')
const share = shallowRef<NodeShare | null>(null)

watch(
  () => props.node?.id,
  () => {
    userId.value = null
    share.value = null
    error.value = ''
  },
)

async function load() {
  if (!props.node || !userId.value) return
  loading.value = true
  error.value = ''
  share.value = null
  try {
    share.value = await networkApi.nodeShare(props.node.id, userId.value)
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

watch(userId, () => void load())
</script>

<template>
  <div class="flex flex-col gap-1">
    <NFormItem>
      <template #label><FieldLabel :text="t('node.shareUser')" :help="t('node.shareHint')" /></template>
      <RefSelect resource="users" :model-value="userId" @update:model-value="(v) => (userId = (v as string | null) ?? null)" />
    </NFormItem>
    <div v-if="loading" class="flex justify-center py-6"><NSpin size="small" /></div>
    <NAlert v-else-if="error" type="error" :show-icon="false">{{ error }}</NAlert>
    <div v-else-if="share" class="flex flex-col items-center gap-3">
      <NAlert v-if="share.granted === false" type="warning" :show-icon="false" class="w-full">{{ t('node.shareNotGranted') }}</NAlert>
      <div v-if="share.qr_text || share.uri" class="rounded-lg border border-line bg-white p-3">
        <NQrCode
          :value="share.qr_text || share.uri"
          :size="232"
          :padding="0"
          color="#1b1a17"
          background-color="#ffffff"
          error-correction-level="M"
        />
      </div>
      <div class="w-full rounded-md border border-line bg-surface-2 px-3 py-2 text-[12px]">
        <CopyText v-if="share.uri" :text="share.uri" />
        <span v-else class="text-ink-3">{{ t('node.shareEmpty') }}</span>
      </div>
      <p class="m-0 text-center text-[11.5px] text-ink-3">{{ t('node.shareSensitive') }}</p>
    </div>
  </div>
</template>
