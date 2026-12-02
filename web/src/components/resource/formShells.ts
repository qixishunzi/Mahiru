import { defineComponent, h, type PropType } from 'vue'
import AppDialog from '@/components/common/AppDialog.vue'

/**
 * Frame of the resource form: a centered dialog, or (inline) the body with a
 * sticky footer, e.g. as the settings tab of a detail dialog.
 */
export const FormShell = defineComponent({
  props: {
    inline: Boolean,
    show: Boolean,
    width: { type: [String, Number] as PropType<string | number>, default: 560 },
    dirty: Boolean,
    heading: { type: String, default: '' },
  },
  emits: ['open', 'close'],
  setup(p, { slots, emit }) {
    return () =>
      p.inline
        ? h('div', { class: 'flex flex-col' }, [
            slots.default?.(),
            h('div', { class: 'sticky bottom-0 mt-2 border-t border-line bg-surface py-3' }, slots.footer?.()),
          ])
        : h(
            AppDialog,
            {
              show: p.show,
              title: p.heading,
              width: p.width,
              maskClosable: !p.dirty,
              'onUpdate:show': (v: boolean) => (v ? emit('open') : emit('close')),
            },
            { default: slots.default, footer: slots.footer },
          )
  },
})
