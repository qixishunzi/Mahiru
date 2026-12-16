<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCollapse, NCollapseItem } from 'naive-ui'
import { ArrowUpCircle, KeyRound, ListPlus, ShieldOff } from '@lucide/vue'
import type { AgentTask, Server } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { enumLabel } from '@/utils/labels'
import TimeText from '@/components/common/TimeText.vue'
import TaskDispatchDialog from '@/components/ops/TaskDispatchDialog.vue'
import InstallCommand from './InstallCommand.vue'
import ServerConfigPanel from './ServerConfigPanel.vue'
import ServerBundlePanel from './ServerBundlePanel.vue'
import { revokeServerCredential, rotateServerCredential } from './actions'
import { agentUpgrade, cardFromServer } from './serverCard'
import AgentUpgradeDialog from './AgentUpgradeDialog.vue'

// Agent connection: install command, credential, structured tasks and the
// configuration the panel pushes to it.
const props = defineProps<{ server: Server }>()
const emit = defineEmits<{ changed: []; task: [AgentTask] }>()
const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.can('servers:write'))
const canExec = computed(() => auth.can('servers:exec_task'))
const dispatchShow = ref(false)
const canUpgrade = computed(() => auth.can('updates:write'))
const upgrade = computed(() => agentUpgrade(props.server))
// newer version → upgrade; same version → reinstall it (repairs a broken install); nothing shipped → no button
const target = computed(() => upgrade.value || props.server.agent_latest || '')
const upgradeShow = ref(false)
const upgradeCards = computed(() => [cardFromServer(props.server)])
function upgradeAgent() {
  if (target.value) upgradeShow.value = true
}

async function rotate() {
  if (await rotateServerCredential(props.server)) emit('changed')
}
async function revoke() {
  if (await revokeServerCredential(props.server)) emit('changed')
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <section class="m-panel p-5">
      <div class="mb-3 flex flex-wrap items-start justify-between gap-2">
        <div>
          <h3 class="m-0 text-[14px] font-semibold">{{ t('srv.drawer.agent') }}</h3>
          <div class="mt-1 flex flex-wrap gap-x-3 text-[12.5px] text-ink-3">
            <span>
              {{ t('fields.agent_version') }} <span class="mono text-ink-2">{{ server.agent_version || '—' }}</span>
              <span v-if="upgrade" class="mono text-brand"> → {{ upgrade }}</span>
            </span>
            <span>{{ t('fields.connected_via') }} {{ server.connected_via ? enumLabel(server.connected_via) : '—' }}</span>
            <span>{{ t('srv.heartbeat') }} <TimeText :value="server.last_heartbeat_at" /></span>
          </div>
        </div>
        <div v-if="canWrite || canExec || (canUpgrade && target)" class="flex flex-wrap gap-2">
          <NButton
            v-if="canUpgrade && target"
            size="small"
            :type="upgrade ? 'primary' : 'default'"
            :secondary="!upgrade"
            :disabled="server.status !== 'online'"
            @click="upgradeAgent"
          >
            <template #icon><ArrowUpCircle :size="14" /></template>
            {{ upgrade ? t('srv.upgradeAgentTo', { version: upgrade }) : t('srv.reinstallAgent') }}
          </NButton>
          <NButton v-if="canExec" size="small" secondary @click="dispatchShow = true">
            <template #icon><ListPlus :size="14" /></template>
            {{ t('srv.dispatchTask') }}
          </NButton>
          <NButton v-if="canWrite" size="small" secondary @click="rotate">
            <template #icon><KeyRound :size="14" /></template>
            {{ t('srv.rotateCredential') }}
          </NButton>
          <NButton v-if="canWrite" size="small" secondary type="error" @click="revoke">
            <template #icon><ShieldOff :size="14" /></template>
            {{ t('srv.revokeCredential') }}
          </NButton>
        </div>
      </div>
      <InstallCommand v-if="canWrite" :server-id="server.id" />
    </section>

    <ServerConfigPanel :server-id="server.id" :server-name="server.name" @changed="emit('changed')" />

    <NCollapse>
      <NCollapseItem :title="t('srv.cfgView.title')" name="bundle">
        <ServerBundlePanel :server-id="server.id" />
      </NCollapseItem>
    </NCollapse>

    <TaskDispatchDialog
      v-model:show="dispatchShow"
      :server-id="server.id"
      :server-name="server.name"
      @created="(task: AgentTask) => emit('task', task)"
    />
    <AgentUpgradeDialog v-model:show="upgradeShow" :cards="upgradeCards" :preselect="[server.id]" @finished="emit('changed')" />
  </div>
</template>
