<script setup lang="ts">
import FieldLabel from '@/components/common/FieldLabel.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NForm, NFormItem, NInput, NModal, NRadioButton, NRadioGroup } from 'naive-ui'
import { Trash2 } from '@lucide/vue'
import type { User } from '@/api/types'
import { isApiError } from '@/api/client'
import { invitesApi, inviteLink, usersApi, type CreateUserInput, type UserInvite } from '@/api/users'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import CopyText from '@/components/common/CopyText.vue'
import TimeText from '@/components/common/TimeText.vue'
import { meetsPasswordPolicy } from '@/utils/password'
import RefSelect from '@/components/resource/RefSelect.vue'
import PasswordField from './PasswordField.vue'

// "Add user": fill in the account yourself (POST /users), or create a
// single-use invite link with an expiry; the invited person then picks their
// own user name, email and password (POST /user-invites).
const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ 'update:show': [boolean]; created: [User] }>()
const { t } = useI18n()

const form = ref({ username: '', email: '', password: '', plan_id: null as string | null, parent_id: null as string | null, remark: '' })
const errors = ref<Record<string, string>>({})
const saving = ref(false)

const tab = ref<'manual' | 'invite'>('manual')

// --- invite links -------------------------------------------------------------
const EXPIRY_HOURS = [24, 72, 168, 720]
const expiresHours = ref(168)
const inviteRemark = ref('')
const creating = ref(false)
const fresh = ref<UserInvite | null>(null)
const invites = ref<UserInvite[]>([])
const active = computed(() => invites.value.filter((i) => i.status === 'active' && i.id !== fresh.value?.id))

async function loadInvites() {
  try {
    invites.value = await invitesApi.list()
  } catch (e) {
    reportError(e)
  }
}
async function createInvite() {
  creating.value = true
  try {
    fresh.value = await invitesApi.create({ expires_hours: expiresHours.value, remark: inviteRemark.value.trim() || undefined })
    inviteRemark.value = ''
    void loadInvites()
  } catch (e) {
    reportError(e)
  } finally {
    creating.value = false
  }
}
async function revoke(iv: UserInvite) {
  if (!(await confirmDialog({ content: t('invite.revokeConfirm'), danger: true }))) return
  try {
    await invitesApi.remove(iv.id)
    if (fresh.value?.id === iv.id) fresh.value = null
    void loadInvites()
  } catch (e) {
    reportError(e)
  }
}
const expiryLabel = (h: number) => (h < 24 ? t('invite.hours', { n: h }) : t('invite.days', { n: h / 24 }))

watch(
  () => props.show,
  (s) => {
    if (!s) return
    form.value = { username: '', email: '', password: '', plan_id: null, parent_id: null, remark: '' }
    errors.value = {}
    fresh.value = null
    inviteRemark.value = ''
    expiresHours.value = 168
  },
)
watch(
  () => [props.show, tab.value] as const,
  ([s, tb]) => {
    if (s && tb === 'invite') void loadInvites()
  },
)

function validate(): boolean {
  const e: Record<string, string> = {}
  const u = form.value.username.trim()
  if (u.length < 3 || u.length > 64 || /[\s@/]/.test(u)) e.username = t('usr.create.usernameRule')
  if (form.value.email && !form.value.email.includes('@')) e.email = t('usr.create.emailRule')
  if (form.value.password && !meetsPasswordPolicy(form.value.password)) e.password = t('auth.passwordWeak')
  errors.value = e
  return !Object.keys(e).length
}

async function submit() {
  if (!validate()) return
  saving.value = true
  try {
    const f = form.value
    const input: CreateUserInput = { username: f.username.trim() }
    if (f.email.trim()) input.email = f.email.trim()
    if (f.password) input.password = f.password
    if (f.plan_id) input.plan_id = f.plan_id
    if (f.parent_id) input.parent_id = f.parent_id
    if (f.remark.trim()) input.remark = f.remark.trim()
    const user = await usersApi.create(input)
    feedback.success(t('usr.created'))
    emit('created', user)
    emit('update:show', false)
  } catch (e) {
    if (isApiError(e) && e.details.length) errors.value = e.fieldErrors()
    reportError(e)
  } finally {
    saving.value = false
  }
}

const status = (k: string) => (errors.value[k] ? 'error' : undefined)
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="t('usr.addUser')"
    style="width: min(560px, calc(100vw - 32px))"
    @update:show="emit('update:show', $event)"
  >
    <NRadioGroup v-model:value="tab" class="mb-4">
      <NRadioButton value="manual">{{ t('invite.tabManual') }}</NRadioButton>
      <NRadioButton value="invite">{{ t('invite.tabInvite') }}</NRadioButton>
    </NRadioGroup>

    <div v-if="tab === 'invite'" class="flex min-h-[360px] flex-col gap-4">
      <NFormItem :label="t('invite.validFor')" :show-feedback="false">
        <NRadioGroup v-model:value="expiresHours">
          <NRadioButton v-for="h in EXPIRY_HOURS" :key="h" :value="h">{{ expiryLabel(h) }}</NRadioButton>
        </NRadioGroup>
      </NFormItem>
      <NFormItem :label="t('fields.remark')" :show-feedback="false">
        <NInput v-model:value="inviteRemark" :maxlength="255" :placeholder="t('invite.remarkPlaceholder')" />
      </NFormItem>
      <div class="flex justify-end">
        <NButton type="primary" :loading="creating" @click="createInvite">{{ t('invite.create') }}</NButton>
      </div>
      <div v-if="fresh" class="rounded-md border border-brand bg-brand-softer px-3 py-2.5">
        <div class="mb-1 text-[12.5px] text-ink-2">{{ t('invite.created') }} · <TimeText :value="fresh.expires_at" mode="absolute" /></div>
        <CopyText :text="inviteLink(fresh)" />
      </div>
      <div v-if="active.length">
        <div class="m-eyebrow mb-2">{{ t('invite.active') }}</div>
        <div class="flex flex-col divide-y divide-line rounded-md border border-line">
          <div v-for="iv in active" :key="iv.id" class="flex items-center gap-2 px-3 py-2 text-[12.5px]">
            <div class="min-w-0 flex-1">
              <CopyText :text="inviteLink(iv)" />
              <div class="text-ink-3">
                <span v-if="iv.remark">{{ iv.remark }} · </span>{{ t('invite.expires') }}
                <TimeText :value="iv.expires_at" mode="absolute" />
              </div>
            </div>
            <NButton size="tiny" quaternary type="error" :aria-label="t('invite.revoke')" @click="revoke(iv)">
              <template #icon><Trash2 :size="13" /></template>
            </NButton>
          </div>
        </div>
      </div>
    </div>

    <NForm v-else label-placement="top" require-mark-placement="right-hanging" @submit.prevent="submit">
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :label="t('fields.username')" required :validation-status="status('username')" :feedback="errors.username">
          <NInput v-model:value="form.username" :input-props="{ autocomplete: 'off' }" />
        </NFormItem>
        <NFormItem :label="t('fields.email')" :validation-status="status('email')" :feedback="errors.email">
          <NInput v-model:value="form.email" :input-props="{ autocomplete: 'off', type: 'email' }" />
        </NFormItem>
      </div>
      <NFormItem :validation-status="status('password')" :feedback="errors.password">
        <template #label><FieldLabel :text="t('usr.initialPassword')" :help="t('usr.create.passwordHint')" /></template>
        <PasswordField v-model="form.password" optional />
      </NFormItem>
      <div class="grid grid-cols-1 gap-x-4 sm:grid-cols-2">
        <NFormItem :validation-status="status('plan_id')" :feedback="errors.plan_id">
          <template #label><FieldLabel :text="t('usr.create.plan')" :help="t('usr.create.planHint')" /></template>
          <RefSelect v-model="form.plan_id" resource="plans" :filters="{ status: 'active' }" />
        </NFormItem>
      </div>
      <NFormItem :label="t('fields.parent_id')" :validation-status="status('parent_id')" :feedback="errors.parent_id">
        <RefSelect v-model="form.parent_id" resource="users" />
      </NFormItem>
      <NFormItem :label="t('fields.remark')">
        <NInput v-model:value="form.remark" type="textarea" :rows="2" />
      </NFormItem>
      <div class="flex justify-end gap-2">
        <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" attr-type="submit" :loading="saving">{{ t('common.create') }}</NButton>
      </div>
    </NForm>
  </NModal>
</template>
