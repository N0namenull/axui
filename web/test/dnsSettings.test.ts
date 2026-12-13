import assert from 'node:assert/strict'
import { test } from 'node:test'
import { dnsUpstreamsIncomplete } from '../src/dnsSettings.ts'

const primary = 'https://one.example/dns-query'
const secondary = 'tls://two.example:853'
const extra = '192.0.2.53'

test('an unchanged legacy list does not block an unrelated edit', () => {
  assert.equal(dnsUpstreamsIncomplete([], []), false)
  assert.equal(dnsUpstreamsIncomplete([primary], [primary]), false)
})

test('a changed list accepts one upstream and rejects a missing or duplicate priority server', () => {
  assert.equal(dnsUpstreamsIncomplete([extra], [primary, secondary]), false)
  assert.equal(dnsUpstreamsIncomplete([], [primary]), true)
  assert.equal(dnsUpstreamsIncomplete(['', secondary], []), true)
  assert.equal(dnsUpstreamsIncomplete([primary, ' '], []), true)
  assert.equal(dnsUpstreamsIncomplete([primary, primary], []), true)
  assert.equal(dnsUpstreamsIncomplete([primary, secondary], []), false)
})
