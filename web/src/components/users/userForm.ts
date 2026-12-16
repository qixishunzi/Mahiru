import { h } from 'vue'
import { NInputNumber } from 'naive-ui'
import type { FormFieldContext, FormFieldOverride } from '@/components/resource/types'
import UnitInput from '@/components/resource/UnitInput.vue'
import RatioInput from '@/components/billing/RatioInput.vue'

type Translate = (key: string) => string

/** Shared form overrides for editing a user (UserDrawer settings tab + UsersPage edit dialog). */
export function userFormOverrides(
  t: Translate,
  hasField: (name: string) => boolean = () => true,
): Record<string, FormFieldOverride> {
  const rateField = (name: 'speed_up_bps' | 'speed_down_bps'): FormFieldOverride => ({
    render: (ctx: FormFieldContext) =>
      h(UnitInput, {
        kind: 'rate',
        zeroUnlimited: true,
        modelValue: typeof ctx.model[name] === 'number' ? (ctx.model[name] as number) : 0,
        disabled: ctx.mode === 'edit' && !!ctx.field.immutable,
        placeholder: t('nlim.fromPlan'),
        'onUpdate:modelValue': (v: number | null) => {
          ctx.model[name] = v ?? 0
        },
      }),
  })

  const intLimitField = (name: 'conn_limit' | 'device_limit'): FormFieldOverride => ({
    render: (ctx: FormFieldContext) => {
      const cur = typeof ctx.model[name] === 'number' ? (ctx.model[name] as number) : 0
      return h(NInputNumber, {
        value: cur === 0 ? null : cur,
        min: ctx.field.min ?? 0,
        max: ctx.field.max,
        clearable: true,
        precision: 0,
        disabled: ctx.mode === 'edit' && !!ctx.field.immutable,
        placeholder: t('nlim.fromPlan'),
        class: 'w-full',
        'onUpdate:value': (v: number | null) => {
          ctx.model[name] = v ?? 0
        },
      })
    },
  })

  return {
    node_limits: { hidden: () => true },
    speed_up_bps: rateField('speed_up_bps'),
    speed_down_bps: rateField('speed_down_bps'),
    conn_limit: intLimitField('conn_limit'),
    device_limit: intLimitField('device_limit'),
    ratio_num: {
      label: t('usr.columns.ratio'),
      render: (ctx: FormFieldContext) =>
        h(RatioInput, {
          num: ctx.model.ratio_num as number | null,
          den: ctx.model.ratio_den as number | null,
          onUpdate: (r: { num: number; den: number }) => {
            ctx.model.ratio_num = r.num
            if (hasField('ratio_den')) ctx.model.ratio_den = r.den
          },
        }),
    },
    ratio_den: { hidden: () => hasField('ratio_num') },
  }
}
