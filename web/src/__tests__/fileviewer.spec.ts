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
    props: ['imgs', 'visible', 'index', 'loop', 'moveDisabled', 'swipeTolerance'],
    emits: ['hide', 'on-index-change'],
    template:
      '<div class="lightbox-stub" :data-index="index" :data-count="imgs.length" :data-move-disabled="String(moveDisabled)" :data-swipe-tolerance="String(swipeTolerance)" @click="$emit(\'hide\')" />',
  },
}));
// happy-dom 不是完整浏览器 DOM，真实 DOMPurify 在此环境下会误删正常标签；
// 单元测试替身只保留"确实经过 sanitize"这一契约（真浏览器净化行为另由
// 集成验证覆盖）。
vi.mock('dompurify', () => ({
  default: {
    sanitize: (html: string) =>
      html.replace(/<script[\s\S]*?<\/script>/gi, '').replace(/\son\w+="[^"]*"/gi, ''),
  },
}));
const hlsMock = vi.hoisted(() => ({ supported: true, instances: [] as any[] }));
vi.mock('hls.js', () => {
  class FakeHls {
    static Events = { ERROR: 'error' };
    static isSupported() {
      return hlsMock.supported;
    }
    handlers: Record<string, (...args: any[]) => void> = {};
    source = '';
    media: any = null;
    destroyed = false;
    constructor() {
      hlsMock.instances.push(this);
    }
    on(evt: string, cb: (...args: any[]) => void) {
      this.handlers[evt] = cb;
    }
    loadSource(u: string) {
      this.source = u;
    }
    attachMedia(el: any) {
      this.media = el;
    }
    destroy() {
      this.destroyed = true;
    }
  }
  return { default: FakeHls };
});
vi.mock('codemirror', () => ({ basicSetup: [] }));
vi.mock('@codemirror/theme-one-dark', () => ({ oneDark: [] }));
vi.mock('@codemirror/language-data', () => ({ languages: [] }));

import FileViewer from '../components/files/FileViewer.vue';

enableAutoUnmount(afterEach);

const get = vi.fn();
const put = vi.fn();

function mountViewer(props: {
  path: string;
  name: string;
  kind: 'image' | 'video' | 'audio' | 'text';
  mime?: string;
  images?: Array<{ path: string; name: string }>;
  imageIndex?: number;
}) {
  return mount(FileViewer, { props, attachTo: document.body });
}

beforeEach(() => {
  get.mockReset();
  put.mockReset();
  hlsMock.supported = true;
  hlsMock.instances.length = 0;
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

describe('FileViewer Markdown 渲染切换', () => {
  it('打开 .md 出现渲染按钮，切到渲染模式显示渲染后的内容并净化脚本', async () => {
    get.mockResolvedValue({
      path: '/data/README.md',
      content: '# 标题\n\n**粗体**\n\n<script>alert(1)</script>\n',
      size: 50,
      mtime: 1,
    });
    const w = mountViewer({ path: '/data/README.md', name: 'README.md', kind: 'text' });
    await flushPromises();
    const btn = w.find('.md-toggle');
    expect(btn.exists()).toBe(true);
    expect(btn.text()).toBe('渲染');
    expect(w.find('.fv-markdown').exists()).toBe(false);

    await btn.trigger('click');
    expect(w.find('.md-toggle').text()).toBe('编辑');
    const md = w.find('.fv-markdown');
    expect(md.exists()).toBe(true);
    expect(md.find('h1').text()).toBe('标题');
    expect(md.find('strong').text()).toBe('粗体');
    expect(md.find('script').exists()).toBe(false);
    expect(md.text()).not.toContain('alert(1)');

    await w.find('.md-toggle').trigger('click');
    expect(w.find('.md-toggle').text()).toBe('渲染');
    expect(w.find('.fv-markdown').exists()).toBe(false);
    expect(w.find('textarea.cm-stub').exists()).toBe(true);
  });

  it('普通文本文件没有渲染切换按钮', async () => {
    get.mockResolvedValue({ path: '/data/a.txt', content: 'hello', size: 5, mtime: 1 });
    const w = mountViewer({ path: '/data/a.txt', name: 'a.txt', kind: 'text' });
    await flushPromises();
    expect(w.find('.md-toggle').exists()).toBe(false);
  });

  it('渲染模式使用当前未保存的编辑内容', async () => {
    get.mockResolvedValue({ path: '/data/doc.md', content: '# old', size: 5, mtime: 1 });
    const w = mountViewer({ path: '/data/doc.md', name: 'doc.md', kind: 'text' });
    await flushPromises();
    await w.find('textarea.cm-stub').setValue('# new');
    await w.find('.md-toggle').trigger('click');
    expect(w.find('.fv-markdown h1').text()).toBe('new');
  });
});

const GALLERY = [
  { path: '/data/a.png', name: 'a.png' },
  { path: '/data/b.png', name: 'b.png' },
  { path: '/data/c.png', name: 'c.png' },
];

function mountGallery(imageIndex = 0) {
  return mountViewer({ path: GALLERY[imageIndex].path, name: GALLERY[imageIndex].name, kind: 'image', images: GALLERY, imageIndex });
}

function lightboxComp(w: ReturnType<typeof mountViewer>) {
  return w.findComponent({ name: 'VueEasyLightbox' });
}

describe('FileViewer 图片画廊切换', () => {
  it('传入全部图片、当前下标与切换阈值；默认未放大时禁拖动', () => {
    const w = mountGallery(1);
    const lb = w.find('.lightbox-stub');
    expect(lb.attributes('data-count')).toBe('3');
    expect(lb.attributes('data-index')).toBe('1');
    expect(lb.attributes('data-swipe-tolerance')).toBe('80');
    expect(lb.attributes('data-move-disabled')).toBe('true');
    expect(lightboxComp(w).props('loop')).toBe(false);
  });

  it('灯箱报 on-index-change 时同步当前下标', async () => {
    const w = mountGallery(1);
    lightboxComp(w).vm.$emit('on-index-change', 1, 2);
    await flushPromises();
    expect(w.find('.lightbox-stub').attributes('data-index')).toBe('2');
  });

  it('放大时解除 moveDisabled（滑动改移动视角）；恢复 1 倍后重新禁用', async () => {
    const w = mountGallery(1);
    const zoomed = document.createElement('div');
    zoomed.className = 'vel-img-wrapper';
    zoomed.style.transform = 'translate(-50%, -50%) scale(2) rotate(0deg)';
    document.body.appendChild(zoomed);
    await new Promise((r) => setTimeout(r, 0));
    await flushPromises();
    expect(w.find('.lightbox-stub').attributes('data-move-disabled')).toBe('false');

    zoomed.style.transform = 'translate(-50%, -50%) scale(1) rotate(0deg)';
    await new Promise((r) => setTimeout(r, 0));
    await flushPromises();
    expect(w.find('.lightbox-stub').attributes('data-move-disabled')).toBe('true');
    zoomed.remove();
  });

  it('PC 左右方向键与滑动等价（到边界不循环、放大时也切）', async () => {
    const w = mountGallery(1);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }));
    await flushPromises();
    expect(w.find('.lightbox-stub').attributes('data-index')).toBe('2');
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }));
    await flushPromises();
    expect(w.find('.lightbox-stub').attributes('data-index')).toBe('2'); // 已在最后一张
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft' }));
    await flushPromises();
    expect(w.find('.lightbox-stub').attributes('data-index')).toBe('1');
  });

  it('没有传 images 时退化为单张', () => {
    const w = mountViewer({ path: '/data/a.png', name: 'a.png', kind: 'image' });
    expect(w.find('.lightbox-stub').attributes('data-count')).toBe('1');
    expect(w.find('.lightbox-stub').attributes('data-index')).toBe('0');
  });
});

describe('FileViewer 视频与图片', () => {
  it('MP4 原生视频直连 /fs/play（不走 HLS）; 加载完成前显示加载提示，格式不支持时给下载兜底', async () => {
    const w = mountViewer({ path: '/v.mp4', name: 'v.mp4', kind: 'video', mime: 'video/mp4' });
    const v = w.find('video.fv-video');
    expect(v.exists()).toBe(true);
    expect(v.attributes('src')).toBe('/api/fs/play?path=%2Fv.mp4');
    expect(v.attributes('controls')).toBeDefined();
    expect(hlsMock.instances).toHaveLength(0);
    expect(w.find('.fv-media-loading').exists()).toBe(true);
    expect(w.find('.fv-fallback').exists()).toBe(false);
    await v.trigger('loadedmetadata');
    expect(w.find('.fv-media-loading').exists()).toBe(false);
    expect(w.find('.fv-fallback').exists()).toBe(false);
    await v.trigger('error');
    expect(w.find('.fv-fallback').text()).toContain('无法播放');
    expect(w.find('.fv-fallback a').attributes('href')).toBe('/api/fs/download?path=%2Fv.mp4');
  });

  it('AVI 等非原生视频由 hls.js 接管：加载播放列表并绑定 video，不走整文件转码', async () => {
    const w = mountViewer({ path: '/v.avi', name: 'v.avi', kind: 'video', mime: 'video/x-msvideo' });
    await flushPromises();
    const v = w.find('video.fv-video');
    expect(v.exists()).toBe(true);
    expect(v.attributes('src')).toBeUndefined();
    expect(hlsMock.instances).toHaveLength(1);
    const inst = hlsMock.instances[0];
    expect(inst.source).toBe('/api/fs/hls/playlist?path=%2Fv.avi');
    expect(inst.media).toBe(v.element);
    expect(w.find('.fv-media-loading').exists()).toBe(true);
    await v.trigger('loadedmetadata');
    expect(w.find('.fv-media-loading').exists()).toBe(false);
    w.unmount();
    expect(inst.destroyed).toBe(true);
  });

  it('HLS 致命错误时退回 /fs/play 整文件转码路径，仍失败则显示下载兜底', async () => {
    const w = mountViewer({ path: '/v.avi', name: 'v.avi', kind: 'video', mime: 'video/x-msvideo' });
    await flushPromises();
    const inst = hlsMock.instances[0];
    inst.handlers['error']({}, { fatal: true });
    await flushPromises();
    const v = w.find('video.fv-video');
    expect(inst.destroyed).toBe(true);
    expect(v.attributes('src')).toBe('/api/fs/play?path=%2Fv.avi');
    await v.trigger('error');
    expect(w.find('.fv-fallback').text()).toContain('无法播放');
  });

  it('音频用原生 audio 指向 /fs/play; 格式不支持时给下载兜底', async () => {
    const w = mountViewer({ path: '/a.mp3', name: 'a.mp3', kind: 'audio' });
    const a = w.find('audio.fv-audio');
    expect(a.exists()).toBe(true);
    expect(a.attributes('src')).toBe('/api/fs/play?path=%2Fa.mp3');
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
