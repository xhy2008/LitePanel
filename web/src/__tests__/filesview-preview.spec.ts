import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { createRouter, createMemoryHistory } from 'vue-router';
import FilesView from '../views/FilesView.vue';
import FileRow from '../components/files/FileRow.vue';
import { setApi, resetApi } from '../api/inject';
import type { FsEntry, ListPage } from '../api/files';

vi.mock('vue-codemirror', () => ({
  Codemirror: {
    name: 'Codemirror',
    props: ['modelValue', 'extensions'],
    emits: ['update:modelValue'],
    template: '<textarea class="cm-stub" :value="modelValue" />',
  },
}));
vi.mock('vue-easy-lightbox', () => ({
  default: {
    name: 'VueEasyLightbox',
    props: ['imgs', 'visible', 'index', 'loop'],
    emits: ['hide', 'on-index-change'],
    template: '<div class="lightbox-stub" :data-index="index" :data-count="imgs.length" />',
  },
}));
vi.mock('codemirror', () => ({ basicSetup: [] }));
vi.mock('@codemirror/theme-one-dark', () => ({ oneDark: [] }));
vi.mock('@codemirror/language-data', () => ({ languages: [] }));

enableAutoUnmount(afterEach);

function entry(name: string, over: Partial<FsEntry> = {}): FsEntry {
  return {
    name, is_dir: false, is_symlink: false, size: 10, mtime: 1700000000,
    mime: 'text/plain', mode: '-rw-r--r--', ...over,
  };
}

const get = vi.fn();
const put = vi.fn();

async function mk(entries: FsEntry[]) {
  const listPage: ListPage = { path: '/data', page: 1, size: 500, total: entries.length, entries };
  get.mockImplementation(async (url: string) => {
    if (url.startsWith('/api/fs/roots')) return { roots: [] };
    if (url.startsWith('/api/fs/list')) return listPage;
    if (url.startsWith('/api/fs/trash')) return { items: [] };
    if (url.startsWith('/api/fs/text')) return { path: '/data/a.txt', content: 'hello', size: 5, mtime: 1 };
    return {};
  });
  put.mockResolvedValue({ path: '/data/a.txt', size: 5, mtime: 2 });
  resetApi();
  setApi({ get, put, post: vi.fn(), del: vi.fn(), patch: vi.fn() } as never, vi.fn() as never);

  const pinia = createPinia();
  setActivePinia(pinia);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: FilesView }, { path: '/term', name: 'term', component: { template: '<div/>' } }],
  });
  await router.push('/');
  const w = mount(FilesView, { global: { plugins: [router, pinia], stubs: { AppIcon: true } } });
  await flushPromises();
  return w;
}

async function waitUntil(pred: () => boolean, timeout = 2000) {
  const start = Date.now();
  while (Date.now() - start < timeout) {
    await flushPromises();
    if (pred()) return;
    await new Promise((r) => setTimeout(r, 10));
  }
  await flushPromises();
}

beforeEach(() => {
  get.mockReset();
  put.mockReset();
});

describe('FilesView 在线查看入口', () => {
  it('右键文本文件有"查看/编辑"，点击打开编辑器并请求文本内容', async () => {
    const w = await mk([entry('a.txt')]);
    const ev: any = new Event('contextmenu', { bubbles: true, cancelable: true });
    ev.clientX = 20;
    ev.clientY = 20;
    w.findComponent(FileRow).find('.row').element.dispatchEvent(ev);
    await flushPromises();
    const item = w.findAll('.menu .mi').find((m) => m.text().includes('查看/编辑'));
    expect(item).toBeTruthy();
    await item!.trigger('click');
    await waitUntil(() => get.mock.calls.some((c) => String(c[0]) === '/api/fs/text?path=%2Fdata%2Fa.txt'));
    await waitUntil(() => w.find('textarea.cm-stub').exists());
    expect(get.mock.calls.some((c) => String(c[0]) === '/api/fs/text?path=%2Fdata%2Fa.txt')).toBe(true);
    expect(w.find('textarea.cm-stub').exists()).toBe(true);
  });

  it('单击文件行直接打开查看器', async () => {
    const w = await mk([entry('a.txt')]);
    await w.findComponent(FileRow).find('.row').trigger('click');
    await waitUntil(() => w.find('textarea.cm-stub').exists());
    expect(w.find('textarea.cm-stub').exists()).toBe(true);
  });

  it('点圆圈选中单个文件后选择栏出现查看按钮', async () => {
    const w = await mk([entry('a.txt')]);
    await w.findComponent(FileRow).find('.chk').trigger('click'); // 勾选
    await flushPromises();
    const btn = w.findAll('.selbar .tb').find((b) => b.text().includes('查看/编辑'));
    expect(btn).toBeTruthy();
    await btn!.trigger('click');
    await waitUntil(() => w.find('textarea.cm-stub').exists());
    expect(w.find('textarea.cm-stub').exists()).toBe(true);
  });

  it('图片单击打开灯箱，不请求文本接口', async () => {
    const w = await mk([entry('p.png', { mime: 'image/png' })]);
    await w.findComponent(FileRow).find('.row').trigger('click');
    await waitUntil(() => w.find('.lightbox-stub').exists());
    expect(w.find('.lightbox-stub').exists()).toBe(true);
    expect(get.mock.calls.some((c) => String(c[0]).startsWith('/api/fs/text'))).toBe(false);
  });

  it('图片查看器带上当前目录的全部图片与当前下标', async () => {
    const w = await mk([
      entry('a.png', { mime: 'image/png' }),
      entry('b.txt', { mime: 'text/plain' }),
      entry('c.jpg', { mime: 'image/jpeg' }),
    ]);
    await w.findAllComponents(FileRow)[2].find('.row').trigger('click');
    await waitUntil(() => w.find('.lightbox-stub').exists());
    const lb = w.find('.lightbox-stub');
    expect(lb.attributes('data-count')).toBe('2');
    expect(lb.attributes('data-index')).toBe('1');
  });

  it('不可预览的文件：菜单无查看入口，单击给出提示且不选中', async () => {
    const w = await mk([entry('a.zip', { mime: 'application/zip' })]);
    const ev: any = new Event('contextmenu', { bubbles: true, cancelable: true });
    ev.clientX = 20;
    ev.clientY = 20;
    w.findComponent(FileRow).find('.row').element.dispatchEvent(ev);
    await flushPromises();
    expect(w.findAll('.menu .mi').some((m) => m.text().includes('查看'))).toBe(false);
    await w.find('.scrim').trigger('click');
    await w.findComponent(FileRow).find('.chk').trigger('click'); // 取消勾选
    await w.findComponent(FileRow).find('.row').trigger('click');
    await flushPromises();
    expect(w.find('.hint').text()).toContain('不支持在线查看');
    expect(w.find('.selbar').exists()).toBe(false);
  });
});
