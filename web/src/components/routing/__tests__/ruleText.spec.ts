import { describe, expect, it } from 'vitest'
import { domainsText, ipsText, parseDomains, parseIps } from '../routingModel'

describe('rule text boxes', () => {
  it('reads Xray style domain entries', () => {
    expect(parseDomains('geosite:openai, example.com full:a.b.c，keyword:ads regexp:^x\d+')).toEqual({
      geosite: ['openai'],
      domain: ['a.b.c'],
      domain_suffix: ['example.com'],
      domain_keyword: ['ads'],
      domain_regex: ['^x\d+'],
    })
  })

  it('reads IP entries', () => {
    expect(parseIps('geoip:cn, 10.0.0.0/8 AS13335 asn:15169')).toEqual({ geoip: ['cn'], asn: [13335, 15169], ip_cidr: ['10.0.0.0/8'] })
  })

  it('round-trips', () => {
    const d = parseDomains('geosite:netflix, full:x.com, y.com, keyword:k, regexp:r')
    expect(parseDomains(domainsText(d))).toEqual(d)
    const i = parseIps('geoip:private, as1, 1.2.3.4/32')
    expect(parseIps(ipsText(i))).toEqual(i)
  })
})
