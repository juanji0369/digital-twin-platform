export class ApiError extends Error {
  constructor(
    public code: number,
    message: string,
  ) {
    super(message)
  }
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch('/api' + path, {
    credentials: 'same-origin',
    ...init,
    headers: init?.body
      ? { 'Content-Type': 'application/json', ...init.headers }
      : init?.headers,
  })
  const envelope = await response.json().catch(() => null)
  if (!response.ok || envelope?.code !== 200) {
    if (
      response.status === 401 &&
      path !== '/management/login' &&
      path !== '/management/session'
    ) {
      window.dispatchEvent(new Event('monitoring:expired'))
    }
    throw new ApiError(response.status, envelope?.message ?? '服务暂不可用')
  }
  return envelope.data as T
}
export const pathFor = (gateway: string) =>
  '/gateway/' + encodeURIComponent(gateway)
export const messageFor = (error: unknown) =>
  error instanceof Error ? error.message : '操作失败'
