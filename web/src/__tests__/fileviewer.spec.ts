import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils';
import { setApi, resetApi } from '../api/inject';

vi.mock('vue-codemirror', () => ({
  Codemirror: {
    name: 'Codemirror',
    props: ['modelValue', 'extensions'],
    emits: ['update:modelValue'],
    template:
      '<textarea class="cm-stub" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />',
  },
}));
vi.mock('vue-easy-lightbox', () => ({
  default: {
    name: 'VueEasyLightbox',
    props: ['imgs', 'visible'],
    emits: ['hide'],
    template: '<div class="lightbox-stub" @click="$emit(\'hide\')" />',
  },
}));
vi.mock('codemirror', () => ({ basicSetup: [] }));
vi.mock('@codemirror/theme-one-dark', () => ({ oneDark: [] }));
vi.mock('@codemirror/language-data', () => ({ languages: [] }));

import FileViewer from '../components/files/FileViewer.vue';

enableAutoUnmount(afterEach);

const get = vi.fn();
const put = vi.fn();

function mountViewer(props: { path: string; name: string; kind: 'image' | 'video' | 'audio' | 'text' }) {
  return mount(FileViewer, { props, attachTo: document.body });
}

beforeEach(() => {
  get.mockReset();
  put.mockReset();
  resetApi();
  setApi({ get, put } as never, vi.fn() as never);
  document.body.innerHTML = '';
});

describe('FileViewer 文本查看/编辑', () => {
  it('加载内容、修改后标未保存、保存调用 PUT 并清脏', async () => {
    get.mockResolvedValue({ path: '/data/a.txt', content: 'hello', size: 5, mtime: 1 });
    put.mockResolvedValue({ path: '/data/a.txt', size: 6, mtime: 2 });
    const w = mountViewer({ path: '/data/a.txt', name: 'a.txt', kind: 'text' });
    await flushPromises();

    expect(get).toHaveBeenCalledWith('/api/fs/text?path=%2Fdata%2Fa.txt');
    const ta = w.find('textarea.cm-stub');
    expect((ta.element as HTMLTextAreaElement).value).toBe('hello');
    expect(w.find('.fv-dirty').exists()).toBe(false);
    expect(w.find('.fv-btn.primary').attributes('disabled')).toBeDefined();

    await ta.setValue('hello!');
    expect(w.find('.fv-dirty').exists()).toBe(true);
    await w.find('.fv-btn.primary').trigger('click');
    await flushPromises();
    expect(put).toHaveBeenCalledWith('/api/fs/text', { path: '/data/a.txt', content: 'hello!' });
    expect(w.find('.fv-dirty').exists()).toBe(false);
    expect(w.text()).toContain('已保存');
    expect(w.emitted('saved')).toHaveLength(1);
  });

  it('保存失败原样显示后端错误且保持脏状态', async () => {
    get.mockResolvedValue({ path: '/a.txt', content: 'x', size: 1, mtime: 1 });
    put.mockRejectedValue({ message: '磁盘只读' });
    const w = mountViewer({ path: '/a.txt', name: 'a.txt', kind: 'text' });
    await flushPromises();
    await w.find('textarea.cm-stub').setValue('y');
    await w.find('.fv-btn.primary').trigger('click');
    await flushPromises();
    expect(w.find('.fv-err').text()).toContain('磁盘只读');
    expect(w.find('.fv-dirty').exists()).toBe(true);
  });

  it('有未保存修改时关闭要二次确认', async () => {
    get.mockResolvedValue({ path: '/a.txt', content: 'x', size: 1, mtime: 1 });
    const w = mountViewer({ path: '/a.txt', name: 'a.txt', kind: 'text' });
    await flushPromises();
    await w.find('textarea.cm-stub').setValue('changed');
    await w.find('.fv-btn.icon').trigger('click');
    expect(w.emitted('close')).toBeUndefined();
    expect(w.find('.fv-confirm').exists()).toBe(true);

    await w.find('.fv-confirm .fv-btn').trigger('click'); // 继续编辑
    expect(w.find('.fv-confirm').exists()).toBe(false);

    await w.find('.fv-btn.icon').trigger('click');
    await w.find('.fv-confirm .fv-btn.danger').trigger('click');
    expect(w.emitted('close')).toHaveLength(1);
  });

  it('没改动时直接关闭', async () => {
    get.mockResolvedValue({ path: '/a.txt', content: 'x', size: 1, mtime: 1 });
    const w = mountViewer({ path: '/a.txt', name: 'a.txt', kind: 'text' });
    await flushPromises();
    await w.find('.fv-btn.icon').trigger('click');
    expect(w.emitted('close')).toHaveLength(1);
  });

  it('加载失败显示后端原因与下载入口，不显示编辑器', async () => {
    get.mockRejectedValue({ message: '文件太大，无法在线查看/编辑' });
    const w = mountViewer({ path: '/big.log', name: 'big.log', kind: 'text' });
    await flushPromises();
    expect(w.text()).toContain('文件太大');
    expect(w.find('textarea.cm-stub').exists()).toBe(false);
    expect(w.find('a.fv-btn').attributes('href')).toBe('/api/fs/download?path=%2Fbig.log');
  });

  it('Ctrl+S 触发保存', async () => {
    get.mockResolvedValue({ path: '/a.txt', content: 'x', size: 1, mtime: 1 });
    put.mockResolvedValue({ path: '/a.txt', size: 2, mtime: 2 });
    const w = mountViewer({ path: '/a.txt', name: 'a.txt', kind: 'text' });
    await flushPromises();
    await w.find('textarea.cm-stub').setValue('xy');
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 's', ctrlKey: true }));
    await flushPromises();
    expect(put).toHaveBeenCalledTimes(1);
  });
});

describe('FileViewer 视频与图片', () => {
  it('视频用原生 video 指向 raw 地址；格式不支持时给下载兜底', async () => {
    const w = mountViewer({ path: '/v.mkv', name: 'v.mkv', kind: 'video' });
    const v = w.find('video.fv-video');
    expect(v.exists()).toBe(true);
    expect(v.attributes('src')).toBe('/api/fs/raw?path=%2Fv.mkv');
    expect(v.attributes('controls')).toBeDefined();
    await v.trigger('error');
    expect(w.find('.fv-fallback').text()).toContain('无法播放');
    expect(w.find('.fv-fallback a').attributes('href')).toBe('/api/fs/download?path=%2Fv.mkv');
  });

  it('音频用原生 audio 指向 raw 地址；格式不支持时给下载兜底', async () => {
    const w = mountViewer({ path: '/a.mp3', name: 'a.mp3', kind: 'audio' });
    const a = w.find('audio.fv-audio');
    expect(a.exists()).toBe(true);
    expect(a.attributes('src')).toBe('/api/fs/raw?path=%2Fa.mp3');
    expect(a.attributes('controls')).toBeDefined();
    await a.trigger('error');
    expect(w.find('.fv-fallback').text()).toContain('无法播放');
    expect(w.find('.fv-fallback a').attributes('href')).toBe('/api/fs/download?path=%2Fa.mp3');
  });

  it('图片交给灯箱，灯箱关闭即关闭查看器', async () => {
    const w = mountViewer({ path: '/p.png', name: 'p.png', kind: 'image' });
    expect(w.find('.lightbox-stub').exists()).toBe(true);
    await w.find('.lightbox-stub').trigger('click');
    expect(w.emitted('close')).toHaveLength(1);
  });
});
