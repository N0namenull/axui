import { test } from 'node:test'
import assert from 'node:assert/strict'
import { disableGeoSource, selectorText, setGeoSelectors, valuesFromText } from '../src/geoDraft.ts'
import type { Config, Group } from '../src/types.ts'

function config(): Config {
  return {
    micro_geo: { site: 'site-digest', ip: 'ip-digest' },
    groups: [{ name: 'rules', target: 'direct', entries: ['example.test'], geosite_tags: ['category-a'], countries: ['US'] }],
  } as Config
}

test('Geo selectors normalize edited lists and omit empty selector fields', () => {
  const group: Group = { name: 'rules', target: 'direct', entries: [] }
  setGeoSelectors(group, 'site', valuesFromText(' category-a \n\ncategory-b\r\n'))
  assert.deepEqual(group.geosite_tags, ['category-a', 'category-b'])
  assert.equal(selectorText(group.geosite_tags), 'category-a\ncategory-b')
  setGeoSelectors(group, 'site', [])
  assert.equal('geosite_tags' in group, false)
})

test('disabling one Geo source clears only its digest and dependent draft selectors', () => {
  const draft = config()
  assert.equal(disableGeoSource(draft, 'site'), 1)
  assert.deepEqual(draft.micro_geo, { ip: 'ip-digest' })
  assert.equal('geosite_tags' in draft.groups![0], false)
  assert.deepEqual(draft.groups![0].countries, ['US'])
  assert.deepEqual(draft.groups![0].entries, ['example.test'])
  assert.equal(disableGeoSource(draft, 'ip'), 1)
  assert.equal('micro_geo' in draft, false)
  assert.equal('countries' in draft.groups![0], false)
})
