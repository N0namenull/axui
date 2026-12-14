import type { Config } from './types'

type RoutingDraft = Pick<Config, 'connections' | 'dns' | 'groups' | 'networks' | 'clients'>

// Keep referenced targets intact; deleting one must not change where traffic goes.
export function removeConnection(cfg: RoutingDraft, id: string): boolean {
  if (cfg.dns.connection === id
    || cfg.groups?.some((group) => group.target === id)
    || cfg.networks?.some((network) => network.target === id)
    || cfg.clients?.some((client) => client.target === id)) return false
  const connections = cfg.connections
  if (!connections) return false
  const index = connections.findIndex((connection) => connection.id === id)
  if (index < 0) return false
  connections.splice(index, 1)
  return true
}
