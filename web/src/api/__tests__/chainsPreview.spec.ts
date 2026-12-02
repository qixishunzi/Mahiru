import { describe, expect, it } from 'vitest'
import { parseChainPreview } from '../chains'

describe('parseChainPreview', () => {
  it('reads the untagged Go plan', () => {
    const rules = parseChainPreview({
      Rules: [
        {
          ServerID: 'srv_a',
          GraphNodeID: 'n1',
          EdgeKey: 'chn_1:n1:srv_a',
          Name: 'n1',
          Protocol: 'tcp',
          ListenPort: 23001,
          Targets: [{ address: '203.0.113.5', port: 24001, weight: 1 }],
          Strategy: 'round_robin',
          Engine: 'userspace',
          Entry: true,
        },
      ],
      Entries: [],
    })
    expect(rules).toEqual([
      {
        server_id: 'srv_a',
        graph_node_id: 'n1',
        edge_key: 'chn_1:n1:srv_a',
        name: 'n1',
        protocol: 'tcp',
        listen_port: 23001,
        targets: [{ address: '203.0.113.5', port: 24001, weight: 1 }],
        strategy: 'round_robin',
        engine: 'userspace',
        entry: true,
      },
    ])
  })

  it('accepts snake_case and rejects unknown payloads', () => {
    const rules = parseChainPreview({ rules: [{ server_id: 'srv_b', listen_port: 1, targets: null }] })
    expect(rules?.[0]).toMatchObject({ server_id: 'srv_b', listen_port: 1, targets: [], entry: false })
    expect(parseChainPreview(null)).toBeNull()
    expect(parseChainPreview({ Rules: 'x' })).toBeNull()
  })
})
