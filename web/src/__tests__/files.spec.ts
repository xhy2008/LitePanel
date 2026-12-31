import { describe, it, expect, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import AppIcon from '../components/AppIcon.vue';
import { hasIcon } from '../components/iconPaths';
import {
  joinPath,
  crumbOf,
  parentOf,
  sizeLabel,
  mtimeLabel,
  listQuery,
  iconFor,
  typeLabel,
  previewKind,
  previewVerb,
  rawUrl,
  playUrl,
  hlsPlaylistUrl,
  needsHlsVideo,
  readText,
  writeText,
  extractArchive,
} from '../api/files';
import { setApi, resetApi } from '../api/inject';
import type { FsEntry } from '../api/files';

function e(name: string, over: Partial<FsEntry> = {}): FsEntry {
  return { name, is_dir: false, is_symlink: false, size: 0, mtime: 0, mime: '', mode: '', ...over };
}

describe('joinPath', () => {
  it('普通目录拼一个斜杠', () => {
    expect(joinPath('/data/x', 'a.txt')).toBe('/data/x/a.txt');
  });

  // 根目录必须特判："//" 在 f2fs 上的解释与 "/" 不同，列表显示正常而
  // 后续 stat/download 全 404 —— 只在根目录点文件才复现的裂法最难查。
  it('根目录不产生双斜杠', () => {
    expect(joinPath('/', 'data')).toBe('/data');
  });

  // 空目录时也必须给绝对路径。后端明确拒绝"按进程 cwd 解释相对路径"
  // （M6-T1 的禁令：同一个参数在开发机与目标机指向不同目录），
  // 这里若拼出 'data'，得到的就是一个随面板启动方式漂移的删除目标。
  it('空目录也拼成绝对路径，绝不产出相对路径', () => {
    expect(joinPath('', 'data')).toBe('/data');
  });

  it('不去理会重复的尾斜杠以外的东西（交给后端 AbsClean）', () => {
    expect(joinPath('/data/', 'a')).toBe('/data/a');
  });
});

describe('crumbOf / parentOf', () => {
  it('每一段可点，且第一项是根', () => {
    expect(crumbOf('/data/www/app')).toEqual([
      { label: '/', path: '/' },
      { label: 'data', path: '/data' },
      { label: 'www', path: '/data/www' },
      { label: 'app', path: '/data/www/app' },
    ]);
  });

  it('根目录只有一项（根上没有"上一级"）', () => {
    expect(crumbOf('/')).toEqual([{ label: '/', path: '/' }]);
    expect(parentOf('/')).toBe('/');
  });

  it('一级目录的父是根，不是空串', () => {
    expect(parentOf('/data')).toBe('/');
    expect(parentOf('/data/www')).toBe('/data');
  });
});

describe('parentOf / crumbOf 对脏输入', () => {
  // 这两个函数被面包屑的 computed 直接调用：抛异常 = 整个视图渲染崩溃、
  // 白屏且没有错误条。store 现在不会再把 undefined 灌进来，但"传进来
  // 任何脏值也只是显示不好、绝不抛"才是能放心的契约。
  const junk = [undefined, null, '', 0] as unknown as string[];
  it('脏输入返回根而不抛异常', () => {
    for (const v of junk) {
      expect(() => parentOf(v)).not.toThrow();
      expect(parentOf(v)).toBe('/');
      expect(() => crumbOf(v)).not.toThrow();
      expect(crumbOf(v)).toEqual([{ label: '/', path: '/' }]);
    }
  });
});

describe('sizeLabel', () => {
  it('0 显示 "0 B" 而不是空', () => {
    expect(sizeLabel(0)).toBe('0 B');
  });
  it('字节不换算', () => {
    expect(sizeLabel(1023)).toBe('1023 B');
  });
  it('进位到合适单位', () => {
    expect(sizeLabel(1536)).toBe('1.5 KB');
    expect(sizeLabel(5 * 1024 * 1024)).toBe('5.0 MB');
    expect(sizeLabel(3.5 * 1024 ** 4)).toBe('3.5 TB');
  });
  it('大数不留小数', () => {
    expect(sizeLabel(1500 * 1024 * 1024)).toBe('1.5 GB');
    expect(sizeLabel(200 * 1024 * 1024)).toBe('200 MB');
  });
  it('负数与 NaN 显示未知', () => {
    expect(sizeLabel(-1)).toBe('—');
    expect(sizeLabel(NaN)).toBe('—');
  });
});

describe('mtimeLabel', () => {
  const now = new Date(2026, 5, 15, 12, 0, 0).getTime();
  it('当年给 月-日 时:分', () => {
    const t = new Date(2026, 4, 3, 9, 5, 0).getTime() / 1000;
    expect(mtimeLabel(t, now)).toBe('05-03 09:05');
  });
  it('跨年补年份', () => {
    const t = new Date(2025, 11, 31, 23, 59, 0).getTime() / 1000;
    expect(mtimeLabel(t, now)).toBe('2025-12-31');
  });
  it('0 回空串（没有 mtime 就别编一个时间）', () => {
    expect(mtimeLabel(0, now)).toBe('');
  });
});

describe('listQuery', () => {
  // 断言的是"能原样还原"，不是"等于 encodeURIComponent 的输出"：
  // URLSearchParams 把空格编成 '+'（Go 的 Query().Get 会还原成空格），
  // 逐字比对会在编码方式变了但同样正确时报假红。
  it('中文与空格路径能无损往返', () => {
    const q = listQuery({ path: '/data/中文 目录' });
    expect(q).not.toMatch(/[\u4e00-\u9fff]/); // 不能把原始 UTF-8 塞进 URL
    const back = new URLSearchParams(q).get('path');
    expect(back).toBe('/data/中文 目录');
  });
  it('只带非默认值（URL 短且可分享）', () => {
    const q = listQuery({ path: '/x' });
    expect(q).toBe('path=%2Fx');
  });
  it('desc → order=desc，hidden → show_hidden=1（后端只认这两个写法）', () => {
    const q = listQuery({ path: '/x', desc: true, hidden: true, sort: 'size', page: 3, size: 50 });
    expect(q).toContain('order=desc');
    expect(q).toContain('show_hidden=1');
    expect(q).toContain('sort=size');
    expect(q).toContain('page=3');
    expect(q).toContain('size=50');
  });
});

describe('typeLabel', () => {
  // 属性面板要给出「类型」这一行。类型只认后端按内容识别出的 MIME，
  // 前端不按扩展名猜：认不出来就老实说「文件」。
  const e = (over: Partial<FsEntry> = {}): FsEntry => ({
    name: 'x', is_dir: false, is_symlink: false, size: 1, mtime: 0,
    mime: 'application/octet-stream', mode: '-rw-r--r--', ...over,
  });

  it('目录与符号链接优先于 mime/扩展名', () => {
    expect(typeLabel(e({ name: 'sub', is_dir: true, mime: 'text/plain' }))).toBe('目录');
    // 指向目录的链接在列表里 is_dir=false + is_symlink=true：说「符号链接」
    // 比说「目录」准确 —— 删它不会删掉目标。
    expect(typeLabel(e({ is_symlink: true, is_dir: true }))).toBe('符号链接');
  });

  it('按 mime 主类给出可读名称（含带 charset 参数）', () => {
    expect(typeLabel(e({ mime: 'text/plain; charset=utf-8' }))).toBe('文本');
    expect(typeLabel(e({ mime: 'image/png' }))).toBe('图片');
    expect(typeLabel(e({ mime: 'video/mp4' }))).toBe('视频');
    expect(typeLabel(e({ mime: 'audio/flac' }))).toBe('音频');
    expect(typeLabel(e({ mime: 'application/pdf' }))).toBe('PDF');
    expect(typeLabel(e({ mime: 'application/zip' }))).toBe('压缩包');
    expect(typeLabel(e({ mime: 'application/json' }))).toBe('JSON');
    expect(typeLabel(e({ mime: 'text/csv; charset=utf-8' }))).toBe('表格');
    expect(typeLabel(e({ mime: 'text/x-shellscript' }))).toBe('脚本');
  });

  // 类型只认内容识别的 MIME：扩展名故意与内容不一致时，标签跟着 MIME 走。
  it('不看扩展名，只看 mime', () => {
    expect(typeLabel(e({ name: 'a.md', mime: 'text/plain; charset=utf-8' }))).toBe('文本');
    expect(typeLabel(e({ name: 'a.tar.gz', mime: 'application/zip' }))).toBe('压缩包');
    expect(typeLabel(e({ name: 'fake.png', mime: 'text/plain' }))).toBe('文本');
    expect(typeLabel(e({ name: 'noext', mime: 'image/png' }))).toBe('图片');
  });

  // application/octet-stream 是「不知道」的意思。把它翻成「程序」会让每个
  // 未知文件都显示成可执行 —— 用户据此以为能双击运行，或者不敢删。
  it('octet-stream 是「不知道」而不是「程序」', () => {
    expect(typeLabel(e({ name: 'mystery.bin', mime: 'application/octet-stream' }))).toBe('文件');
    expect(typeLabel(e({ name: 'run.sh', mime: 'application/octet-stream' }))).toBe('文件');
    expect(typeLabel(e({ name: 'app.exe', mime: 'application/x-msdownload' }))).toBe('程序');
  });

  it('认不出来就说文件，不瞎猜', () => {
    expect(typeLabel(e({ name: 'mystery', mime: '' }))).toBe('文件');
    expect(typeLabel(e({ name: 'x.qqq', mime: 'application/x-qqq' }))).toBe('文件');
  });
});

describe('iconFor', () => {
  const m = (name: string, mime: string): FsEntry => ({
    name, is_dir: false, is_symlink: false, size: 1, mtime: 0, mime, mode: '-rw-r--r--',
  });
  const cases: Array<[FsEntry, string]> = [
    [m('dir', 'inode/directory'), 'folder'],
    [{ ...m('dir', ''), is_dir: true }, 'folder'],
    [m('a.zip', 'application/zip'), 'zip'],
    [m('a.tar.gz', 'application/gzip'), 'zip'],
    [m('a.PNG', 'image/png'), 'image'],
    [m('a.mp3', 'audio/mpeg'), 'audio'],
    [m('a.mp4', 'video/mp4'), 'video'],
    [m('a.go', 'text/plain; charset=utf-8'), 'doc'],
    [m('a.js', 'text/javascript'), 'code'],
    [m('a.json', 'application/json'), 'code'],
    [m('a.txt', 'text/plain; charset=utf-8'), 'doc'],
    [m('mystery.bin', 'application/octet-stream'), 'file'],
  ];

  it.each(cases.map(([en, want]) => [en.name, en, want] as const))('%s', (_n, en, want) => {
    expect(iconFor(en)).toBe(want);
  });

  // AppIcon 对未知名字是 PATHS[name] ?? []，静默画空 SVG ——
  // "图标没了"在页面上几乎看不出来。名字从 iconFor 的真实输出里取：
  // 硬编码名单只会保护测试自己写的那几个字，实现换成任意错名字照绿。
  it('iconFor 用到的每个图标名都有图形定义', () => {
    const names = [...new Set(cases.map(([en]) => iconFor(en)))];
    for (const n of names) {
      expect(hasIcon(n), `图标 ${n} 缺路径定义`).toBe(true);
      const w = mount(AppIcon, { props: { name: n } });
      expect(w.findAll('path').length, `图标 ${n} 画不出任何路径`).toBeGreaterThan(0);
    }
  });
});


describe('previewKind', () => {
  const f = (name: string, over: Partial<FsEntry> = {}): FsEntry => ({
    name, is_dir: false, is_symlink: false, size: 1, mtime: 0, mime: '', mode: '-rw-r--r--', ...over,
  });
  it('按 mime 识别图片/视频/文本', () => {
    expect(previewKind(f('x', { mime: 'image/png' }))).toBe('image');
    expect(previewKind(f('x', { mime: 'video/mp4' }))).toBe('video');
    expect(previewKind(f('x', { mime: 'audio/mpeg' }))).toBe('audio');
    expect(previewKind(f('x', { mime: 'text/plain' }))).toBe('text');
    expect(previewKind(f('x', { mime: 'application/json' }))).toBe('text');
  });
  it('只看 mime，不看扩展名；带 charset 参数也要认', () => {
    expect(previewKind(f('a.JPG', { mime: 'image/jpeg' }))).toBe('image');
    expect(previewKind(f('a.mkv', { mime: 'video/x-matroska' }))).toBe('video');
    expect(previewKind(f('a.flac', { mime: 'audio/flac' }))).toBe('audio');
    expect(previewKind(f('a.conf', { mime: 'text/plain; charset=utf-8' }))).toBe('text');
    expect(previewKind(f('Makefile', { mime: 'text/plain; charset=utf-8' }))).toBe('text');
    // 扩展名像媒体但后端识别出来是二进制就不给预览
    expect(previewKind(f('fake.png', { mime: 'application/octet-stream' }))).toBeNull();
    expect(previewKind(f('noext'))).toBeNull();
  });
  it('入口文案按类型区分', () => {
    expect(previewVerb('text')).toBe('查看/编辑');
    expect(previewVerb('image')).toBe('查看');
    expect(previewVerb('video')).toBe('播放');
    expect(previewVerb('audio')).toBe('播放');
  });
  it('目录与二进制类型不支持在线查看', () => {
    expect(previewKind(f('sub', { is_dir: true }))).toBeNull();
    expect(previewKind(f('a.zip', { mime: 'application/zip' }))).toBeNull();
  });
});

describe('rawUrl / 文本 API', () => {
  it('rawUrl 编码路径中的特殊字符', () => {
    expect(rawUrl('/data/照片 1.png')).toBe('/api/fs/raw?path=%2Fdata%2F%E7%85%A7%E7%89%87%201.png');
  });
  it('playUrl 编码路径中的特殊字符', () => {
    expect(playUrl('/DISK/out/视频 1.avi')).toBe('/api/fs/play?path=%2FDISK%2Fout%2F%E8%A7%86%E9%A2%91%201.avi');
  });
  it('hlsPlaylistUrl 编码路径；非原生视频才走 HLS', () => {
    expect(hlsPlaylistUrl('/DISK/out/视频 1.avi')).toBe(
      '/api/fs/hls/playlist?path=%2FDISK%2Fout%2F%E8%A7%86%E9%A2%91%201.avi',
    );
    expect(needsHlsVideo('video/x-msvideo')).toBe(true);
    expect(needsHlsVideo('video/x-matroska; charset=binary')).toBe(true);
    expect(needsHlsVideo('video/mp4')).toBe(false);
    expect(needsHlsVideo('video/webm')).toBe(false);
    expect(needsHlsVideo('audio/mpeg')).toBe(false);
    expect(needsHlsVideo('image/png')).toBe(false);
  });
  it('readText / writeText 路径与请求体正确', async () => {
    const get = vi.fn(async () => ({ path: '/a.txt', content: 'hi', size: 2, mtime: 1 }));
    const put = vi.fn(async () => ({ path: '/a.txt', size: 3, mtime: 2 }));
    resetApi();
    setApi({ get, put } as never, vi.fn() as never);
    const tf = await readText('/data/a b.txt');
    expect(get).toHaveBeenCalledWith('/api/fs/text?path=%2Fdata%2Fa%20b.txt');
    expect(tf.content).toBe('hi');
    const saved = await writeText('/data/a b.txt', 'new');
    expect(put).toHaveBeenCalledWith('/api/fs/text', { path: '/data/a b.txt', content: 'new' });
    expect(saved.size).toBe(3);
  });
});


describe('压缩包接口', () => {
  it('extractArchive 提交 path 与 dst 并返回统计', async () => {
    const post = vi.fn(async () => ({ files: 3, bytes: 12 }));
    resetApi();
    setApi({ get: vi.fn(), post } as never, vi.fn() as never);
    const r = await extractArchive('/data/a.zip', '/data/out');
    expect(post).toHaveBeenCalledWith('/api/fs/extract', { path: '/data/a.zip', dst: '/data/out' });
    expect(r).toEqual({ files: 3, bytes: 12 });
  });
});
