import { h, ref } from 'vue'
import { NSpin } from 'naive-ui'
import { i18n } from '@/i18n'
import { resourceApi } from '@/api/resources'
import { isApiError } from '@/api/client'
import type { Reference } from '@/api/types'
import { feedback, getDialog, reportError } from '@/services/feedback'
import { useRefStore } from '@/stores/refs'
import { resourceLabel } from '@/utils/labels'
import ReferenceList from '@/components/resource/ReferenceList.vue'

const t = (k: string, v?: Record<string, unknown>) => (v ? i18n.global.t(k, v) : i18n.global.t(k))

/**
 * Delete with reference checks: the confirmation dialog first loads
 * GET /{res}/{id}/references; when the object is referenced, deletion is
 * blocked and the referencing objects are listed with links. A 409 `in_use`
 * from the server is presented the same way.
 */
export function confirmResourceDelete(resource: string, id: string, label: string): Promise<boolean> {
  const dialog = getDialog()
  return new Promise((resolve) => {
    if (!dialog) {
      resolve(false)
      return
    }
    const refs = ref<Reference[] | null>(null)
    const checkError = ref<string>('')
    let settled = false
    const done = (v: boolean) => {
      if (!settled) {
        settled = true
        resolve(v)
      }
    }
    const content = () => {
      if (refs.value === null && !checkError.value) {
        return h('div', { class: 'flex items-center gap-2 text-ink-3' }, [h(NSpin, { size: 14 }), t('resource.checkingReferences')])
      }
      if (refs.value && refs.value.length) {
        return h('div', { class: 'flex flex-col gap-3' }, [
          h('div', t('resource.deleteBlocked', { label })),
          h(ReferenceList, { refs: refs.value, onNavigate: () => d.destroy() }),
        ])
      }
      // what goes with it (servers: nodes, inbounds and the agent; nodes: plan and routing links)
      const cascade = `resource.deleteCascade.${resource}`
      if (i18n.global.te(cascade)) {
        return h('div', { class: 'flex flex-col gap-2' }, [
          h('div', t('resource.deleteConfirm', { label })),
          h('div', { class: 'text-[12.5px] text-ink-3' }, t(cascade)),
        ])
      }
      return h('div', t('resource.deleteConfirm', { label }))
    }
    const d = dialog.error({
      title: t('resource.deleteTitle', { name: resourceLabel(resource) }),
      content,
      positiveText: t('common.delete'),
      negativeText: t('common.cancel'),
      positiveButtonProps: { disabled: true },
      closable: false,
      onNegativeClick: () => done(false),
      onEsc: () => done(false),
      onMaskClick: () => done(false),
      onPositiveClick: async () => {
        d.loading = true
        try {
          await resourceApi.remove(resource, id)
          useRefStore().invalidate(resource)
          feedback.success(t('resource.deleted'))
          done(true)
          return true
        } catch (e) {
          if (isApiError(e) && e.code === 'in_use') {
            refs.value = e.references
            d.positiveButtonProps = { disabled: true }
          } else {
            reportError(e)
          }
          return false
        } finally {
          d.loading = false
        }
      },
    })
    resourceApi
      .references(resource, id)
      .then((r) => {
        refs.value = r
        d.positiveButtonProps = { disabled: r.length > 0 }
      })
      .catch(() => {
        // The references endpoint failing must not block deletion; the server
        // still enforces reference checks and answers 409 in_use.
        refs.value = []
        checkError.value = 'unavailable'
        d.positiveButtonProps = { disabled: false }
      })
  })
}
