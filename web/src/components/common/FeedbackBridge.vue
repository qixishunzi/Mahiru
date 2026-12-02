<script setup lang="ts">
import { useDialog, useLoadingBar, useMessage, useNotification } from 'naive-ui'
import { useRouter } from 'vue-router'
import { registerFeedback } from '@/services/feedback'

// Captures the provider APIs so plain modules can show feedback, and drives
// the top loading bar during route changes.
registerFeedback(useMessage(), useNotification(), useDialog())

const bar = useLoadingBar()
const router = useRouter()
router.beforeEach(() => {
  bar.start()
})
router.afterEach(() => {
  bar.finish()
})
router.onError(() => {
  bar.error()
})
</script>

<template>
  <span hidden />
</template>
