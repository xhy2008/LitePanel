import { getApi } from './inject';

// 与后端 internal/filemgr 的 Entry/ListPage/Root/TrashItem 一一对应。
// 字段名保持 snake_case 同名（与 services.ts / fsJobs.ts 同一条理由：
// HTTP 与 WS 序列化的是同一个 Go 类型，前端自己改名就会与其中一边漂移）。

export interface FsEntry {
  name: string;
  // 列表条目后端**不填** path（一页 500 条重复同一目录前缀是白扔的
  // 字节）；/fs/stat 才填。所以列表里的完整路径必须自己用
  // joinPath(dir, name) 拼 —— 而不能用 entry.path。
  path?: string;
  is_dir: boolean;
  is_symlink: boolean;
  size: number;
  mtime: number;
  mime: string;
  mode: string;
  /** 后端识别为可进入浏览的压缩包（ZIP）；点击行会像目录一样进入。 */
  is_archive?: boolean;
}

export interface ListPage {
  path: string;
  page: number;
  size: number;
  total: number;
  /** 过滤后的整个目录的文件夹/文件数量（不是本页）；旧服务可能缺省。 */
  dirs?: number;
  files?: number;
  entries: FsEntry[];
  /** 当前列表位于压缩包内部（虚拟目录）。 */
  archive?: boolean;
}

export interface FsRoot {
  path: string;
  device: string;
  fstype: string;
  total: number;
  free: number;
  used: number;
  // false = statfs 没成功、容量未知。显示 "—"，不能显示 0/0：
  // "容量取不到"与"盘满了"是两件相反的事。
  measured: boolean;
}

export interface TrashItem {
  id: string;
  name: string;
  origin: string;
  path: string;
  mount: string;
  is_dir: boolean;
  size: number;
  deleted_at: number;
}

export type SortKey = 'name' | 'size' | 'mtime' | 'type';

export interface ListParams {
  path: string;
  page?: number;
  size?: number;
  sort?: SortKey;
  desc?: boolean;
  hidden?: boolean;
}

export function listQuery(p: ListParams): string {
  const q = new URLSearchParams();
  q.set('path', p.path);
  if (p.page) q.set('page', String(p.page));
  if (p.size) q.set('size', String(p.size));
  if (p.sort) q.set('sort', p.sort);
  if (p.desc) q.set('order', 'desc');
  if (p.hidden) q.set('show_hidden', '1');
  return q.toString();
}

/**
 * 拼子项完整路径。
 *
 * 不叫 concat 而单独成函数，是因为根目录这一例必须特判：dir 是 "/" 时
 * 拼出来是 "//a"。f2fs 对 "//" 的解释与 "/" 不同（首个斜杠被折叠的
 * 规则只对前两个成立），列表能显示而后续 stat/download 全 404 —— 一种
 * 只在根目录点文件才复现的裂法最难查。
 */
export function joinPath(dir: string, name: string): string {
  return dir.endsWith('/') ? dir + name : dir + '/' + name;
}

/** 面包屑分段："/data/x" → [{label:'/'}…{label:'data',path:'/data'}…]。 */
export function crumbOf(abs: string): Array<{ label: string; path: string }> {
  const out: Array<{ label: string; path: string }> = [{ label: '/', path: '/' }];
  if (typeof abs !== 'string' || abs === '' || abs === '/') return out;
  let acc = '';
  for (const seg of abs.split('/').filter(Boolean)) {
    acc += '/' + seg;
    out.push({ label: seg, path: acc });
  }
  return out;
}

/** 父目录。根与 '/' 的父是自身（面包屑在根上不再显示"上一级"）。
 *
 * 非字符串输入（undefined / null）一律当根：这两个函数被面包屑的
 * computed 直接调，在这里抛 = 整个视图白屏。store 已经不会灌脏值,
 * 但"最多显示不好、绝不抛"才是能放心的契约。 */
export function parentOf(abs: string): string {
  if (typeof abs !== 'string' || abs === '' || abs === '/') return '/';
  const i = abs.lastIndexOf('/');
  if (i <= 0) return '/';
  return abs.slice(0, i);
}

/** 人类可读体积。0 要显示 "0 B" 而不是空 —— 空文件是真实信息。 */
export function sizeLabel(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '—';
  if (n < 1024) return `${n} B`;
  const u = ['KB', 'MB', 'GB', 'TB'];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 ? Math.round(v) : v.toFixed(1)} ${u[i]}`;
}

/** 列表用的时间：当年 "月-日 时:分"，跨年补年份。 */
export function mtimeLabel(epochSec: number, now = Date.now()): string {
  if (!epochSec) return '';
  const d = new Date(epochSec * 1000);
  const p = (n: number) => (n < 10 ? `0${n}` : String(n));
  const hm = `${p(d.getHours())}:${p(d.getMinutes())}`;
  const md = `${p(d.getMonth() + 1)}-${p(d.getDate())}`;
  return d.getFullYear() === new Date(now).getFullYear() ? `${md} ${hm}` : `${d.getFullYear()}-${md}`;
}

/**
 * 单文件下载地址（设计 8.3）。
 *
 * 路径用 searchParams 编码而不是手拼：文件名里的 & # = 与空格是真实存在
 * 的（"报告 v2 & 终版.pdf" 这种），手拼会把一个合法路径切成两个参数。
 */
export function downloadUrl(path: string): string {
  return `/api/fs/download?path=${encodeURIComponent(path)}`;
}

/**
 * 在线预览原始字节（图片/视频的 <img>/<video> 直连）。
 * 后端回 inline + Content-Type，视频拖动进度条靠 ServeContent 的 Range。
 */
export function rawUrl(path: string): string {
  return `/api/fs/raw?path=${encodeURIComponent(path)}`;
}

/**
 * 在线播放地址（视频/音频）。
 *
 * 与 rawUrl 分开：原生支持的格式（MP4/WebM/MP3 等）后端直接发原字节，
 * AVI/MKV 等浏览器播不了的视频由后端用 ffmpeg 转成 H.264/AAC 的 MP4
 * 再按 Range 发送（首次播放需要等待转码，结果会缓存）。
 */
export function playUrl(path: string): string {
  return `/api/fs/play?path=${encodeURIComponent(path)}`;
}

/**
 * HLS 按需分片播放列表地址（hls.js 用）。
 * 后端 ffprobe 探测时长返回 VOD .m3u8；播放/拖动时 hls.js 按分片请求，
 * 后端才用 ffmpeg 即时转对应时间段，不用等整文件转码。
 */
export function hlsPlaylistUrl(path: string): string {
  return `/api/fs/hls/playlist?path=${encodeURIComponent(path)}`;
}

/** 浏览器原生能直接播的容器；其余视频由 HLS 按需转码接管。 */
const NATIVE_VIDEO_MIMES = new Set(['video/mp4', 'video/webm', 'video/ogg']);

export function needsHlsVideo(mime: string): boolean {
  const m = (mime || '').toLowerCase().split(';')[0].trim();
  return m.startsWith('video/') && !NATIVE_VIDEO_MIMES.has(m);
}

export interface FsTextFile {
  path: string;
  content: string;
  size: number;
  mtime: number;
}

export interface FsTextSaved {
  path: string;
  size: number;
  mtime: number;
}

/** 用后端 du 统计目录大小（字节）；用于属性对话框。 */
export async function dirSize(path: string): Promise<number> {
  const { api } = getApi();
  const r = await api.get<{ size: number }>(`/api/fs/dirsize?path=${encodeURIComponent(path)}`);
  if (typeof r?.size !== 'number') throw new Error('目录大小响应格式不正确');
  return r.size;
}

/** 读取文本文件内容（后端拒绝非 UTF-8 / 超过 2 MiB 的文件）。 */
export async function readText(path: string): Promise<FsTextFile> {
  const { api } = getApi();
  return api.get<FsTextFile>(`/api/fs/text?path=${encodeURIComponent(path)}`);
}

/** 覆盖保存文本文件内容。 */
export async function writeText(path: string, content: string): Promise<FsTextSaved> {
  const { api } = getApi();
  return api.put<FsTextSaved>('/api/fs/text', { path, content });
}

export type PreviewKind = 'image' | 'video' | 'audio' | 'text';

/**
 * 取 MIME 主类型（去掉 `; charset=...` 参数）。
 * 类型一律由后端用 mimetype 按内容识别后放在 entry.mime 里；
 * 前端不再按扩展名猜类型，只按这份 MIME 选图标/查看器/属性文案。
 */
function baseMime(e: FsEntry): string {
  return (e.mime || '').toLowerCase().split(';')[0].trim();
}

const TEXT_MIME_APPS = [
  'application/json',
  'application/xml',
  'application/yaml',
  'application/toml',
  'application/sql',
  'application/javascript',
  'application/x-javascript',
  'application/rtf',
  'application/xhtml+xml',
  'application/x-ndjson',
  'application/x-subrip',
];

function isTextMime(m: string): boolean {
  return m.startsWith('text/') || TEXT_MIME_APPS.includes(m);
}

/**
 * 按后端识别出的 MIME 判断该用哪种查看器（与文件图标、属性文案同一套口径）。
 * null = 不支持在线查看，只能下载。
 */
export function previewKind(e: FsEntry): PreviewKind | null {
  if (e.is_dir) return null;
  const m = baseMime(e);
  if (m.startsWith('image/')) return 'image';
  if (m.startsWith('video/')) return 'video';
  if (m.startsWith('audio/')) return 'audio';
  if (isTextMime(m)) return 'text';
  return null;
}

/** 缩略图地址（图片/视频帧/音频封面由后端生成；拿不到时返回 404）。 */
export function thumbUrl(path: string): string {
  return `/api/fs/thumb?path=${encodeURIComponent(path)}`;
}

/** 该条目是否值得尝试加载缩略图（图片/视频/音频；失败自动退回图标）。 */
export function hasThumbnail(e: FsEntry): boolean {
  const k = previewKind(e);
  return k === 'image' || k === 'video' || k === 'audio';
}

/** 查看入口的按钮/菜单文案（右键菜单、PC 双击提示与选择栏共用同一份）。 */
export function previewVerb(kind: PreviewKind): string {
  if (kind === 'text') return '查看/编辑';
  if (kind === 'image') return '查看';
  return '播放';
}

/**
 * 多选打包下载地址。后端读的是重复的 path= 参数（r.URL.Query()["path"]）,
 * 一个都不能少：少一个就是"静默少打包了一个文件"，而下载下来的 zip
 * 里看不出少了东西。
 */
export interface ExtractResult {
  files: number;
  bytes: number;
}

/** 把整个压缩包解压到 dst（必须已存在的绝对目录）。 */
export async function extractArchive(path: string, dst: string): Promise<ExtractResult> {
  const { api } = getApi();
  return api.post<ExtractResult>('/api/fs/extract', { path, dst });
}

export function zipUrl(paths: string[]): string {
  const q = new URLSearchParams();
  for (const p of paths) q.append('path', p);
  return `/api/fs/zip?${q.toString()}`;
}

/**
 * 属性面板的「类型」文案。类型只看后端识别出的 MIME，不再看扩展名：
 * 认不出来就说「文件」—— 属性对话框里的一个错分类比缺一项更糟，
 * 用户会拿它决定要不要打开 / 删掉。
 */
export function typeLabel(e: FsEntry): string {
  if (e.is_symlink) return '符号链接';
  if (e.is_dir) return '目录';
  const m = baseMime(e);
  const hit = TYPE_WORDS.find(([re]) => re.test(m));
  return hit ? hit[1] : '文件';
}

const TYPE_WORDS: Array<[RegExp, string]> = [
  [/^image\//, '图片'],
  [/^video\//, '视频'],
  [/^audio\//, '音频'],
  [/^text\/(csv|tab-separated-values)$/, '表格'],
  [/^text\/(x-)?(shellscript|javascript|ecmascript)$/, '脚本'],
  [/(^|\/)json/, 'JSON'],
  [/(yaml|toml)/, '配置'],
  [/^text\//, '文本'],
  [/pdf/, 'PDF'],
  [/(zip|gzip|x-tar|7z|rar|xz|bzip2|android\.package-archive)/, '压缩包'],
  [/^application\/(x-msdownload|x-executable|executable)$/, '程序'],
];

const ARCHIVE_MIME = /(zip|gzip|x-tar|7z|rar|xz|bzip2|android\.package-archive)/;
const CODE_MIME = /(json|xml|yaml|toml|sql|javascript|ecmascript|html|css|shellscript|x-python|x-php|x-ruby|x-lua|x-perl|x-c)|\.(cpp|cs|java|go)\+?/;

/** 按后端识别出的 MIME 挑图标（AppIcon 的名字）。 */
export function iconFor(e: FsEntry): string {
  if (e.is_dir) return 'folder';
  const m = baseMime(e);
  if (m === 'inode/directory') return 'folder';
  if (m.startsWith('image/')) return 'image';
  if (m.startsWith('audio/')) return 'audio';
  if (m.startsWith('video/')) return 'video';
  if (ARCHIVE_MIME.test(m)) return 'zip';
  if (isTextMime(m)) {
    return CODE_MIME.test(m) ? 'code' : 'doc';
  }
  return 'file';
}
