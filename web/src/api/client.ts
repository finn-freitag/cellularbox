export class APIError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('X-Requested-With', 'CellularBox')
  if (init.body && !(init.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  const resp = await fetch(path, {
    ...init,
    headers,
    credentials: 'same-origin',
  })
  const text = await resp.text()
  let parsed: unknown = null
  if (text) {
    try {
      parsed = JSON.parse(text)
    } catch {
      parsed = null
    }
  }
  if (!resp.ok) {
    const errObj = (parsed && typeof parsed === 'object' ? parsed : {}) as Record<string, string>
    throw new APIError(
      resp.status,
      errObj.code || 'http_error',
      errObj.error || `Request failed (${resp.status})`,
    )
  }
  return parsed as T
}
