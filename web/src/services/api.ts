const TOKEN_KEY = 'lobby-token-v1'

export interface ApiError {
  code: string
  message: string
}

export class RequestFailed extends Error {
  readonly status: number
  readonly code: string

  constructor(status: number, error: ApiError) {
    super(error.message || `请求失败（${status}）`)
    this.status = status
    this.code = error.code || 'unknown'
  }
}

export function readToken(): string {
  try {
    return localStorage.getItem(TOKEN_KEY) || ''
  } catch {
    return ''
  }
}

export function writeToken(token: string): void {
  try {
    if (token) localStorage.setItem(TOKEN_KEY, token)
    else localStorage.removeItem(TOKEN_KEY)
  } catch {
    // Private browsing modes reject storage; the session simply won't persist.
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  const token = readToken()
  if (token) headers.Authorization = `Bearer ${token}`
  if (body !== undefined) headers['Content-Type'] = 'application/json'

  const response = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  })

  const text = await response.text()
  const payload = text ? JSON.parse(text) : {}
  if (!response.ok) {
    throw new RequestFailed(response.status, payload.error || { code: 'unknown', message: '' })
  }
  return payload as T
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body?: unknown) => request<T>('POST', path, body ?? {}),
  put: <T>(path: string, body?: unknown) => request<T>('PUT', path, body ?? {}),
  del: <T>(path: string) => request<T>('DELETE', path),

  async upload<T>(path: string, form: FormData): Promise<T> {
    const headers: Record<string, string> = {}
    const token = readToken()
    if (token) headers.Authorization = `Bearer ${token}`
    const response = await fetch(path, { method: 'POST', headers, body: form })
    const text = await response.text()
    const payload = text ? JSON.parse(text) : {}
    if (!response.ok) {
      throw new RequestFailed(response.status, payload.error || { code: 'unknown', message: '' })
    }
    return payload as T
  },
}

export function relayUrl(roomId: string): string {
  const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const token = encodeURIComponent(readToken())
  return `${protocol}//${location.host}/ws/relay?room=${encodeURIComponent(roomId)}&token=${token}`
}
