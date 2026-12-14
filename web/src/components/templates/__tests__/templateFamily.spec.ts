import { describe, expect, it } from 'vitest'
import { buildTemplateFamilies, parseTemplateName, summarizeChosenTemplates } from '../templateFamily'

describe('templateFamily', () => {
  it('strips pure client tokens while keeping distinct variant qualifiers', () => {
    expect(parseTemplateName('全分流（Mihomo · Fake-IP）')).toEqual({ base: '全分流', qualifier: 'Fake-IP' })
    expect(parseTemplateName('全分流（Mihomo · Redir-Host）')).toEqual({ base: '全分流', qualifier: 'Redir-Host' })
    expect(parseTemplateName('分地区（Surge）')).toEqual({ base: '分地区', qualifier: '' })
    expect(parseTemplateName('基础分流（sing-box 1.14+）')).toEqual({ base: '基础分流', qualifier: '' })
  })

  it('keeps Fake-IP and Redir-Host variants selectable without collapsing them', () => {
    const templates = [
      { id: 'tpl_m_fake', name: '全分流（Mihomo · Fake-IP）', format: 'clash' },
      { id: 'tpl_m_redir', name: '全分流（Mihomo · Redir-Host）', format: 'clash' },
      { id: 'tpl_sb', name: '全分流（Sing-box）', format: 'singbox' },
      { id: 'tpl_reg_clash', name: '分地区（Mihomo）', format: 'clash' },
      { id: 'tpl_reg_surge', name: '分地区（Surge）', format: 'surge' },
    ]

    const families = buildTemplateFamilies(templates)
    expect(families.has('全分流（Fake-IP）')).toBe(true)
    expect(families.has('全分流（Redir-Host）')).toBe(true)
    expect(families.get('全分流（Fake-IP）')?.get('clash')?.id).toBe('tpl_m_fake')
    expect(families.get('全分流（Fake-IP）')?.get('singbox')?.id).toBe('tpl_sb')
    expect(families.get('全分流（Redir-Host）')?.get('clash')?.id).toBe('tpl_m_redir')
    expect(families.get('全分流（Redir-Host）')?.get('singbox')?.id).toBe('tpl_sb')
    // Non-colliding cross-client templates still merge under one base name
    expect(families.has('分地区')).toBe(true)
    expect(families.get('分地区')?.size).toBe(2)

    expect(summarizeChosenTemplates(['tpl_m_redir', 'tpl_sb'], templates)).toBe('全分流（Redir-Host）')
    expect(summarizeChosenTemplates(['tpl_reg_clash', 'tpl_reg_surge'], templates)).toBe('分地区')
  })
})
