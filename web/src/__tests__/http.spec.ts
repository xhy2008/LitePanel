import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApi } from '../api/http';

// http.ts 契约：JSON 请求封装、统一错误体解析。接口不鉴权，所以没有
// CSRF 头与 401 跳登录这回事。
describe('api/http', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });
  afterEach(() => vi.unstubAllGlobals());

  function respond(status: number, body: unknown) {
    fetchMock.mockResolvedValue({
      status,
      ok: status >= 200 && status < 300,
      json: async () => body,
      headers: new Headers(),
    });
  }

  it('GET 不发体也不带 Content-Type', async () => {
    respond(200, { ok: true });
    const api = createApi({ fetch: fetchMock });
    await api.get('/api/settings');
    const [, init] = fetchMock.mock.calls[0];
    expect(init.method).toBe('GET');
    expect(init.headers?.['Content-Type']).toBeUndefined();
  });

  it('POST 发 JSON 体', async () => {
    respond(200, { ok: true });
    const api = createApi({ fetch: fetchMock });
    await api.post('/api/services', { name: 'x' });
    const [, init] = fetchMock.mock.calls[0];
    expect(init.method).toBe('POST');
    expect(init.headers?.['Content-Type']).toBe('application/json');
    expect(init.body).toBe(JSON.stringify({ name: 'x' }));
    expect(init.credentials).toBe('same-origin');
  });

  it('非 2xx 抛出统一错误结构', async () => {
    respond(400, { code: 'bad_path', message: '路径非法', detail: 'x' });
    const api = createApi({ fetch: fetchMock });
    await expect(api.post('/api/fs/mkdir', {})).rejects.toMatchObject({
      code: 'bad_path',
      status: 400,
      message: '路径非法',
      detail: 'x',
    });
  });

  it('204 无体响应返回 null', async () => {
    fetchMock.mockResolvedValue({ status: 204, ok: true, json: async () => ({}) });
    const api = createApi({ fetch: fetchMock });
    await expect(api.post('/api/x')).resolves.toBeNull();
  });
});
