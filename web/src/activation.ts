import type { Group } from './types'
import { computed, isReactive, type ComputedRef } from 'vue'

export type CanonicalEntry = { type: 'domain_suffix' | 'ip_cidr' | 'invalid'; value: string }

// Match model.ParseEntry's distinction between a suffix and a masked prefix.
export function canonicalEntry(raw: string): CanonicalEntry {
  const comment = raw.indexOf('#')
  const value = (comment < 0 ? raw : raw.slice(0, comment)).trim()
  const prefix = maskedPrefix(value)
  if (prefix) return { type: 'ip_cidr', value: prefix }
  const domain = value.replace(/^\*?\.?/, '').replace(/\.$/, '')
  if (domain && !/[\s%/\\:@?#\[\]]/.test(domain)) {
    try {
      // A nonnumeric tail keeps WHATWG URL from rewriting dotted numeric domains as IPv4.
      const tail = '.invalid'
      const host = new URL(`http://${domain}${tail}`).hostname
      const ascii = host.endsWith(tail) ? host.slice(0, -tail.length) : ''
      if (/^\.*[0-9]+\.*$/.test(ascii)) return { type: 'invalid', value: value.toLowerCase() }
      const singleLabel = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(ascii) &&
        (!value.startsWith('*') || value.startsWith('*.'))
      if (ascii.includes('.') || singleLabel) return { type: 'domain_suffix', value: ascii.toLowerCase() }
    } catch {
      // Keep an invalid value distinct until the backend validates the draft.
    }
  }
  return { type: 'invalid', value: value.toLowerCase() }
}

export function entryIdentity(raw: string | CanonicalEntry): string {
  const entry = typeof raw === 'string' ? canonicalEntry(raw) : raw
  return `${entry.type}:${entry.value}`
}


export function valueOff(
  flags: string[] | undefined,
  raw: string,
  identity: (value: string) => string,
): boolean {
  const id = identity(raw)
  return (flags ?? []).some((flag) => identity(flag) === id)
}

const noDisabledEntries: ReadonlySet<string> = new Set()
type EntryActivation = { disabled: ComputedRef<ReadonlySet<string>>; active: ComputedRef<number> }
const entryActivation = new WeakMap<Group, EntryActivation>()

export function disabledEntryKeys(collection: { disabled_entries?: string[] }): ReadonlySet<string> {
  const flags = collection.disabled_entries
  return flags?.length ? new Set(flags.map(entryIdentity)) : noDisabledEntries
}

function reactiveEntryActivation(group: Group): EntryActivation | undefined {
  if (!isReactive(group)) return
  let cached = entryActivation.get(group)
  if (!cached) {
    const disabled = computed(() => disabledEntryKeys(group))
    cached = { disabled, active: computed(() => countActiveEntries(group, disabled.value)) }
    entryActivation.set(group, cached)
  }
  return cached
}

export function groupDisabledEntryKeys(group: Group): ReadonlySet<string> {
  return reactiveEntryActivation(group)?.disabled.value ?? disabledEntryKeys(group)
}

export function entryOff(group: Group, entry: string | CanonicalEntry): boolean {
  const off = groupDisabledEntryKeys(group)
  return off.size !== 0 && off.has(entryIdentity(entry))
}

export function setGroupEnabled(group: Group, enabled: boolean): void {
  if (enabled) delete group.disabled
  else group.disabled = true
}

export function setEntryEnabled(group: Group, entry: string, enabled: boolean): void {
  group.disabled_entries = withFlag(group.disabled_entries, entry, enabled, entryIdentity)
}

// enabled=false stores the original value. Equivalent spellings collapse to one flag.
export function withFlag(
  flags: string[] | undefined,
  raw: string,
  enabled: boolean,
  identity: (value: string) => string,
): string[] | undefined {
  const id = identity(raw)
  const next = (flags ?? []).filter((flag) => identity(flag) !== id)
  if (!enabled) next.push(raw)
  return next.length ? next : undefined
}

function countActiveEntries(group: Group, off: ReadonlySet<string>): number {
  if (!off.size) return group.entries.length
  let count = 0
  for (const entry of group.entries) if (!off.has(entryIdentity(entry))) count++
  return count
}
function addressParts(raw: string): { value: bigint; width: number } | null {
  if (/^(?:0|[1-9][0-9]{0,2})(?:\.(?:0|[1-9][0-9]{0,2})){3}$/.test(raw)) {
    const octets = raw.split('.').map(Number)
    if (octets.some((part) => part > 255)) return null
    return { value: octets.reduce((n, part) => n * 256n + BigInt(part), 0n), width: 32 }
  }
  if (!raw.includes(':') || !/^[\da-f:.]+$/i.test(raw)) return null
  try {
    const host = new URL(`http://[${raw}]/`).hostname.slice(1, -1)
    const halves = host.split('::')
    const left = halves[0] ? halves[0].split(':') : []
    const right = halves[1] ? halves[1].split(':') : []
    const words = halves.length === 1 ? left : [...left, ...Array<string>(8 - left.length - right.length).fill('0'), ...right]
    return { value: words.reduce((n, word) => n * 65536n + BigInt(`0x${word}`), 0n), width: 128 }
  } catch {
    return null
  }
}

function maskedPrefix(raw: string): string | null {
  const slash = raw.indexOf('/')
  const host = slash < 0 ? raw : raw.slice(0, slash)
  const suffix = slash < 0 ? undefined : raw.slice(slash + 1)
  if (suffix !== undefined && !/^(?:0|[1-9][0-9]{0,2})$/.test(suffix)) return null
  const zone = host.indexOf('%')
  if (zone >= 0 && (suffix !== undefined || zone === host.length - 1 || !host.includes(':'))) return null
  const address = addressParts(zone < 0 ? host : host.slice(0, zone))
  if (!address) return null
  const bits = suffix === undefined ? address.width : Number(suffix)
  if (!Number.isInteger(bits) || bits < 0 || bits > address.width) return null
  const shift = BigInt(address.width - bits)
  const masked = (address.value >> shift) << shift
  if (address.width === 32) return `${ipv4String(masked)}/${bits}`
  if ((masked >> 32n) === 0xffffn) return `::ffff:${ipv4String(masked)}/${bits}`
  const words = Array.from({ length: 8 }, (_, index) => ((masked >> BigInt((7 - index) * 16)) & 65535n).toString(16))
  const canonical = new URL(`http://[${words.join(':')}]/`).hostname.slice(1, -1)
  return `${canonical}/${bits}`
}

function ipv4String(address: bigint): string {
  const value = Number(address & 0xffffffffn)
  return `${value >>> 24}.${(value >>> 16) & 255}.${(value >>> 8) & 255}.${value & 255}`
}
