import assert from 'node:assert/strict'
import { test } from 'node:test'
import { removeConnection } from '../src/connectionDraft.ts'

const id = 'edge'
const connection = { id, name: 'Edge', type: 'link' as const, disabled: true }
type Draft = Parameters<typeof removeConnection>[0]

function draft(): Draft {
  return {
    connections: [{ ...connection }],
    groups: [], networks: [], clients: [],
    dns: { listen: '127.0.0.1:5354', fallback: '127.0.0.1:53', upstreams: [] },
  }
}

for (const [section, reference] of Object.entries({
  groups: [{ name: 'Rule', target: id, entries: ['example.test'], disabled: true }],
  networks: [{ name: 'LAN', cidr: '192.0.2.0/24', mode: 'full', target: id }],
  clients: [{ name: 'Phone', mac: '02:00:00:00:00:01', mode: 'full', target: id }],
  dns: { ...draft().dns, route: 'connection', connection: id },
} satisfies Partial<Draft>)) {
  test(`cannot delete a connection still referenced by ${section}`, () => {
    const cfg = { ...draft(), [section]: reference }
    const before = structuredClone(cfg)
    assert.equal(removeConnection(cfg, id), false)
    assert.deepEqual(cfg, before)
  })
}

test('removes an unreferenced connection from the draft', () => {
  const cfg = draft()
  assert.equal(removeConnection(cfg, id), true)
  assert.deepEqual(cfg.connections, [])
})
