import type { Config, Group } from './types'

export type GeoSource = 'site' | 'ip'

export function valuesFromText(text: string): string[] {
  return text.split(/\r\n?|\n/).map(value => value.trim()).filter(Boolean)
}

export function selectorText(values: string[] | undefined): string {
  return values?.join('\n') ?? ''
}

// Removing a snapshot from the draft must also remove selectors that need its data.
export function disableGeoSource(config: Config, source: GeoSource): number {
  if (config.micro_geo) {
    delete config.micro_geo[source]
    if (!config.micro_geo.site && !config.micro_geo.ip) delete config.micro_geo
  }
  let removed = 0
  for (const group of config.groups ?? []) {
    if (source === 'site' && group.geosite_tags?.length) {
      removed += group.geosite_tags.length
      delete group.geosite_tags
    }
    if (source === 'ip' && group.countries?.length) {
      removed += group.countries.length
      delete group.countries
    }
  }
  return removed
}

export function setGeoSelectors(group: Group, source: GeoSource, values: string[]): void {
  if (values.length) {
    group.entries = []
    delete group.udp_ports
    if (source === 'site') delete group.countries
    else delete group.geosite_tags
  }
  if (source === 'site') {
    if (values.length) group.geosite_tags = values
    else delete group.geosite_tags
  } else {
    if (values.length) group.countries = values
    else delete group.countries
  }
}
