import { beforeAll, describe, expect, it } from 'vitest'
import { i18n } from '@/i18n'
import { auditActionLabel } from '../labels'

describe('auditActionLabel', () => {
  beforeAll(() => {
    ;(i18n.global.locale as unknown as { value: string }).value = 'zh-CN'
  })

  it('names hyphenated resources and verbs', () => {
    expect(auditActionLabel('forward-chains.deploy')).toBe('转发链 · 部署')
    expect(auditActionLabel('entitlements.add-traffic')).toContain('增加流量')
  })

  it('names areas that are not resources', () => {
    expect(auditActionLabel('auth.login')).toBe('登录')
    expect(auditActionLabel('updates.agents')).toBe('更新 · 升级 Agent')
    expect(auditActionLabel('profile.avatar')).toBe('个人资料 · 设置头像')
  })

  it('keeps unknown codes as they are', () => {
    expect(auditActionLabel('whatever.frobnicate')).toBe('whatever.frobnicate')
  })
})
