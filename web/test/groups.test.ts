import { test } from 'node:test'
import assert from 'node:assert/strict'
import { groupKey, udpPortsFromText, validUdpPort } from '../src/groups.ts'
import type { Group } from '../src/types.ts'

test('selection identity survives edits and differs between identical groups', () => {
  const first: Group = { name: 'same', target: 'main', entries: ['example.test'] }
  const second: Group = { name: 'same', target: 'main', entries: ['example.test'] }
  const key = groupKey(first)
  first.name = 'renamed'
  assert.equal(groupKey(first), key)
  assert.notEqual(groupKey(second), key)
})

test('UDP port editor requires a nonempty wholly valid list without changing input order', () => {
  assert.deepEqual(udpPortsFromText('1000-2000\n53\n'), null)
  assert.deepEqual(udpPortsFromText(' 2000 \r\n1000-1500\n'), ['2000', '1000-1500'])
  assert.equal(udpPortsFromText(' \n'), null)
})

test('UDP port tokens use ASCII decimal bounds and exclude reserved DNS/HTTPS ports', () => {
  assert.equal(validUdpPort('1'), true)
  assert.equal(validUdpPort('65535'), true)
  assert.equal(validUdpPort('1000-2000'), true)
  assert.equal(validUdpPort('0'), false)
  assert.equal(validUdpPort('65536'), false)
  assert.equal(validUdpPort('2000-1000'), false)
  assert.equal(validUdpPort('53'), false)
  assert.equal(validUdpPort('443'), false)
  assert.equal(validUdpPort('1000-2000'), true)
})
