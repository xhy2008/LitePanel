// fetch 封装：解析统一错误体。
export interface ApiError {
  code: string;
  message: string;
  status: number;
  detail?: string;
}

export interface HttpDeps {
  fetch: typeof globalThis.fetch;
}

export function createApi(deps: HttpDeps) {
  const doFetch = deps.fetch;

  async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const headers: Record<string, string> = {};
    if (method !== 'GET' && method !== 'HEAD' && body !== undefined) {
      headers['Content-Type'] = 'application/json';
    }
    const res = await doFetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    });

    if (res.status === 204) return null as T;

    let payload: any = null;
    try {
      payload = await res.json();
    } catch {
      payload = null;
    }

    if (!res.ok) {
      const err: ApiError = {
        code: payload?.code ?? 'http_error',
        message: payload?.message ?? `request failed (${res.status})`,
        status: res.status,
        detail: payload?.detail,
      };
      throw err;
    }
    return payload as T;
  }

  return {
    get: <T>(path: string) => request<T>('GET', path),
    post: <T>(path: string, body?: unknown) => request<T>('POST', path, body),
    patch: <T>(path: string, body?: unknown) => request<T>('PATCH', path, body),
    put: <T>(path: string, body?: unknown) => request<T>('PUT', path, body),
    del: <T>(path: string) => request<T>('DELETE', path),
  };
}

export type Api = ReturnType<typeof createApi>;
