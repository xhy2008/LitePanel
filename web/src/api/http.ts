// fetch 封装：解析统一错误体。接口不鉴权，所以没有 401 跳登录这一路。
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

/**
 * 给"不走 api 封装"的请求用同一个 fetch 出口。
 *
 * 分块上传必须自己发请求：api.post 固定把 body JSON 编码，而上传的 body
 * 是原始字节 + 元信息在头里（设计 17 节）。但它仍然要共用同一个 fetch,
 * 这样测试只要换一处注入就能同时接管两条路径；各用各的 fetch 会让
 * "注入替身"这件事出现第二个入口，而第二个入口通常是忘注入的那个。
 */
export function fetcher(): typeof globalThis.fetch {
  return globalThis.fetch.bind(globalThis);
}

let singleton: Api | null = null;

/** 浏览器环境下的默认实例。 */
export function api(): Api {
  if (!singleton) {
    singleton = createApi({ fetch: globalThis.fetch.bind(globalThis) });
  }
  return singleton;
}
