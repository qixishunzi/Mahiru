<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave } from 'vue-router'
import { NTabPane, NTabs } from 'naive-ui'
import { useQueryParam } from '@/composables/useQueryParam'
import { confirmDialog } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import SiteSettingsForm from '@/components/system/SiteSettingsForm.vue'
import TelegramSettingsForm from '@/components/system/TelegramSettingsForm.vue'
import BackupSettingsForm from '@/components/system/BackupSettingsForm.vue'
import CaptchaSettingsForm from '@/components/system/CaptchaSettingsForm.vue'

const { t } = useI18n()
const tab = useQueryParam('tab', 'site')

const siteForm = ref<InstanceType<typeof SiteSettingsForm> | null>(null)
const telegramForm = ref<InstanceType<typeof TelegramSettingsForm> | null>(null)

function hasUnsaved(): boolean {
  if (tab.value === 'site') return !!siteForm.value?.isDirty
  if (tab.value === 'telegram') return !!telegramForm.value?.isDirty
  return false
}

async function confirmLeave(): Promise<boolean> {
  if (!hasUnsaved()) return true
  return confirmDialog({
    title: t('common.unsavedTitle'),
    content: t('common.unsavedLeave'),
  })
}

async function onBeforeLeave(next: string | number, cur: string | number | null): Promise<boolean> {
  if (next === cur) return true
  return confirmLeave()
}

onBeforeRouteLeave(async () => confirmLeave())
</script>

<template>
  <div>
    <PageHeader :title="t('sett.title')" />
    <NTabs v-model:value="tab" type="segment" size="small" class="m-sub-tabs" @before-leave="onBeforeLeave">
      <NTabPane name="site" :tab="t('sett.tabSite')" display-directive="if">
        <div class="pt-4">
          <SiteSettingsForm ref="siteForm" />
        </div>
      </NTabPane>
      <NTabPane name="captcha" :tab="t('captcha.tab')" display-directive="if">
        <div class="pt-4">
          <CaptchaSettingsForm />
        </div>
      </NTabPane>
      <NTabPane name="telegram" :tab="t('sett.tabTelegram')" display-directive="if">
        <div class="pt-4">
          <TelegramSettingsForm ref="telegramForm" />
        </div>
      </NTabPane>
      <NTabPane name="backup" :tab="t('sett.tabBackup')" display-directive="if">
        <div class="flex flex-col gap-3 pt-4">
          <p class="m-0 text-[12.5px] text-ink-3">
            <RouterLink :to="{ name: 'backups' }" class="m-link">{{ t('nav.items.backups') }}</RouterLink>
          </p>
          <div class="m-panel p-5">
            <BackupSettingsForm />
          </div>
        </div>
      </NTabPane>
    </NTabs>
  </div>
</template>
