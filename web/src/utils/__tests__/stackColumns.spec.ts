import { describe, expect, it } from 'vitest'
import { stackColumns } from '../stackColumns'

describe('stackColumns', () => {
  it('keeps expand columns and folds the rest into one', () => {
    const out = stackColumns<{ a: string }>([
      { type: 'expand', renderExpand: () => null },
      { key: 'a', title: 'A' },
      { key: 'b', title: () => 'B' },
      { key: 'actions', title: '' },
    ])
    expect(out).toHaveLength(2)
    expect((out[0] as { type?: string }).type).toBe('expand')
    expect((out[1] as { title?: string }).title).toBe('A')
  })
})
