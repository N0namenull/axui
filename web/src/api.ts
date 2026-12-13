import type { Config, Device, LinkPreview, Session, StatsSnapshot, Status } from './types'
import { ApiError } from './apiError.ts'

export { ApiError } from './apiError.ts'

// The shell uses this callback to show login after an unauthorized request.
let onUnauthorized: () => void = () => {}
let authSession = 0
// Register the application-wide handler for expired or missing authentication.
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

// Preserve status even when an older build or intermediary sends plain text.
function httpError(status: number, text: string): ApiError {
  let detail: unknown
  let code: unknown
  try { ({ error: detail, code } = JSON.parse(text)) } catch { /* Use the status below. */ }
  const message = typeof detail === 'string' && detail ? detail : `HTTP ${status}`
  return new ApiError(status, message, typeof code === 'string' ? code : undefined)
}

type RequestOptions = { oneShotToken?: string }

// Share cookie authentication and the login handler across requests.
async function send(method: string, path: string, body?: unknown, { oneShotToken }: RequestOptions = {}): Promise<Response> {
  const requestedIn = authSession
  const contentHeaders = body === undefined ? undefined : { 'Content-Type': 'application/json' }
  const res = await fetch(path, {
    method,
    credentials: oneShotToken ? 'omit' : 'same-origin',
    redirect: oneShotToken ? 'error' : 'follow',
    headers: oneShotToken ? { ...contentHeaders, Authorization: `Bearer ${oneShotToken}` } : contentHeaders,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) {
    if (res.status === 401 && path !== '/api/login' && path !== '/api/logout' &&
        !oneShotToken && requestedIn === authSession) onUnauthorized()
    throw httpError(res.status, await res.text())
  }
  return res
}

async function request<T>(method: string, path: string, body?: unknown, options?: RequestOptions): Promise<T> {
  const text = await (await send(method, path, body, options)).text()
  return (text ? JSON.parse(text) : undefined) as T
}

// Typed API boundary; callers own draft changes.
export const api = {
  login: (token: string) => request<{ ok: boolean }>('POST', '/api/login', { token }),
  logout: async () => {
    try {
      return await request<{ ok: boolean }>('POST', '/api/logout')
    } finally {
      // Late responses for the logged-out session must not log out its successor.
      authSession++
    }
  },
  // open=true audits trusted-network access when the panel is opened.
  session: (open = false) => request<Session>('GET', `/api/session${open ? '?open=1' : ''}`),
  status: () => request<Status>('GET', '/api/status'),
  config: () => request<Config>('GET', '/api/config'),
  // oneShotToken authorizes this write only; it never creates a session.
  saveConfig: (cfg: Config, oneShotToken?: string) => request<Config>('PUT', '/api/config', cfg, { oneShotToken }),
  validateConfig: (cfg: Config) => request<{ ok: boolean }>('POST', '/api/config/validate', cfg),
  uploadGeoSnapshot: async (source: 'site' | 'ip', file: File) => {
    const requestedIn = authSession
    const res = await fetch(`/api/geo/snapshots/${source}`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/octet-stream' },
      body: file,
    })
    if (!res.ok) {
      if (res.status === 401 && requestedIn === authSession) onUnauthorized()
      throw httpError(res.status, await res.text())
    }
    return await res.json() as { digest: string }
  },
  devices: () => request<Device[]>('GET', '/api/devices'),
  parseLink: (link: string) => request<LinkPreview>('POST', '/api/links/parse', { link }),
  stats: (series = false) => request<StatsSnapshot>('GET', `/api/stats${series ? '?series=1' : ''}`),
}
