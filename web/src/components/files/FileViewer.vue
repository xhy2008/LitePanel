<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue';
import AppIcon from '../AppIcon.vue';
import { Codemirror } from 'vue-codemirror';
import { basicSetup } from 'codemirror';
import { oneDark } from '@codemirror/theme-one-dark';
import { LanguageDescription, type LanguageSupport } from '@codemirror/language';
import { languages } from '@codemirror/language-data';
import type { Extension } from '@codemirror/state';
import VueEasyLightbox from 'vue-easy-lightbox';
import { marked } from 'marked';
import DOMPurify from 'dompurify';
import { downloadUrl, hlsPlaylistUrl, needsHlsVideo, playUrl, rawUrl, readText, writeText } from '../../api/files';
import type Hls from 'hls.js';

// 在线查看 / 简单编辑（图片、视频、文本）。
//
// 四类内容各自用最合适的现成方案：
//   - 图片：vue-easy-lightbox（触屏双指缩放、拖动、旋转、PC 滚轮/键盘）
//   - 原生视频/音频：<video>/<audio> 直连 /fs/play（Range 拖动）
//   - AVI/MKV 等非原生视频：hls.js + 后端按需 HLS 分片，拖动按时间戳
//     只转目标分片，不用等整文件转码
//   - 文本：CodeMirror 6（行号、撤销重做、搜索、按文件名懒加载语法高亮）
//
// 这个组件只做编排与状态展示，不自己实现手势/编辑引擎。它被 FilesView
// 以异步组件方式加载：只有用户真的点了"查看"才把编辑器和灯箱拉下来，
// 不拖累文件页首屏。

export interface ViewerImage {
  path: string;
  name: string;
}

const props = withDefaults(
  defineProps<{
    path: string;
    name: string;
    kind: 'image' | 'video' | 'audio' | 'text';
    /** 后端按内容识别的 MIME；视频据此判断原生播放还是 HLS 接管。 */
    mime?: string;
    /** 当前目录里的图片列表（图片模式下左右切换用）；空时退化为单张。 */
    images?: ViewerImage[];
    imageIndex?: number;
  }>(),
  { mime: '', images: () => [], imageIndex: 0 },
);
const emit = defineEmits<{ close: []; saved: [] }>();

function messageOf(e: unknown): string {
  const m = (e as { message?: string })?.message;
  return m && m.trim() ? m : '操作失败';
}

// ---- 文本 ----

const loading = ref(false);
const saving = ref(false);
const loaded = ref(false);
const loadError = ref('');
const saveError = ref('');
const notice = ref('');
const original = ref('');
const content = ref('');
const langSupport = shallowRef<LanguageSupport | null>(null);
const confirmDiscard = ref(false);
// Markdown 没有独立的 MIME（后端按内容识别仍是 text/plain），只能用文件名
// 与 CodeMirror 语言匹配来认出它；认出来后允许在"编辑/渲染"间切换。
const isMarkdown = ref(false);
const renderMode = ref(false);

const dirty = computed(() => props.kind === 'text' && content.value !== original.value);

const renderedMarkdown = computed(() => {
  if (!isMarkdown.value) return '';
  const html = marked.parse(content.value, { async: false });
  return DOMPurify.sanitize(html);
});

const extensions = computed(() => {
  const out: Extension[] = [basicSetup, oneDark];
  if (langSupport.value) out.push(langSupport.value);
  return out;
});

let noticeTimer: ReturnType<typeof setTimeout> | null = null;
function showNotice(msg: string) {
  notice.value = msg;
  if (noticeTimer) clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => (notice.value = ''), 2500);
}

async function loadText() {
  loading.value = true;
  loadError.value = '';
  try {
    const tf = await readText(props.path);
    original.value = tf.content ?? '';
    content.value = original.value;
    loaded.value = true;
  } catch (e) {
    loadError.value = messageOf(e);
  } finally {
    loading.value = false;
  }
  // 语法高亮失败不能挡住编辑：拿不到语言包就按纯文本打开。
  try {
    const desc = LanguageDescription.matchFilename(languages, props.name);
    isMarkdown.value = !!desc && /markdown/i.test(desc.name);
    if (desc) langSupport.value = await desc.load();
  } catch {
    langSupport.value = null;
  }
  // language-data 被裁剪/匹配不到时按常见 Markdown 扩展名兜底。
  if (!isMarkdown.value) isMarkdown.value = /\.(md|markdown|mdown|mkd)$/i.test(props.name);
}

async function save() {
  if (saving.value || !loaded.value) return;
  saving.value = true;
  saveError.value = '';
  try {
    const r = await writeText(props.path, content.value);
    original.value = content.value;
    showNotice('已保存');
    emit('saved');
  } catch (e) {
    saveError.value = messageOf(e);
  } finally {
    saving.value = false;
  }
}

// ---- 关闭守卫 / 快捷键 ----

function requestClose() {
  if (dirty.value) {
    confirmDiscard.value = true;
    return;
  }
  emit('close');
}

function discardAndClose() {
  confirmDiscard.value = false;
  emit('close');
}

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault();
    if (confirmDiscard.value) confirmDiscard.value = false;
    else requestClose();
    return;
  }
  if (props.kind === 'text' && (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
    e.preventDefault();
    if (loaded.value && dirty.value) void save();
  }
}

onMounted(() => {
  viewerAlive = true;
  window.addEventListener('keydown', onKey);
  window.addEventListener('keydown', onImageKey, true);
  if (props.kind === 'text') void loadText();
  if (props.kind === 'image') void nextTick(startZoomWatch);
  if (isHlsVideo.value) void setupHlsPlayback();
});
onUnmounted(() => {
  viewerAlive = false;
  hlsSeq++;
  destroyHls();
  window.removeEventListener('keydown', onKey);
  window.removeEventListener('keydown', onImageKey, true);
  if (zoomObserver) zoomObserver.disconnect();
  if (noticeTimer) clearTimeout(noticeTimer);
});

// ---- 图片 / 视频 ----

const isHlsVideo = computed(() => props.kind === 'video' && needsHlsVideo(props.mime));
const hlsMode = ref<'direct' | 'hls' | 'native-hls' | 'fallback'>('direct');
const mediaSrc = computed(() => {
  if (!isHlsVideo.value) return playUrl(props.path);
  if (hlsMode.value === 'native-hls') return hlsPlaylistUrl(props.path);
  if (hlsMode.value === 'fallback') return playUrl(props.path);
  return undefined;
});
const videoEl = ref<HTMLVideoElement | null>(null);
let hls: Hls | null = null;
let hlsSeq = 0;
let viewerAlive = true;

function destroyHls() {
  if (!hls) return;
  const inst = hls;
  hls = null;
  inst.destroy();
}

// 用 hls.js 接管非原生视频：只请求播放列表和当前时间分片，拖动由
// hls.js 计算时间戳对应分片，不再依赖 MP4 的 moov 字节索引。
async function setupHlsPlayback() {
  const seq = ++hlsSeq;
  try {
    const { default: HlsCtor } = await import('hls.js');
    if (!viewerAlive || seq !== hlsSeq) return;
    const video = videoEl.value;
    if (!video) return;
    if (HlsCtor.isSupported()) {
      destroyHls();
      // 只预取约 3 个分片（12 秒），起播快、不会一打开就催后端转几十秒；
      // 用户拖到更远位置时 hls.js 再按目标时间请求对应分片。
      hls = new HlsCtor({ enableWorker: true, maxBufferLength: 12 });
      hls.on(HlsCtor.Events.ERROR, (_event, data) => {
        if (!data?.fatal || seq !== hlsSeq || !viewerAlive) return;
        // 播放列表/分片加载失败（例如没装 ffmpeg）：退回整文件转码路径，
        // 由 video 的 error 事件决定是否显示下载兜底。
        destroyHls();
        hlsMode.value = 'fallback';
        mediaLoading.value = true;
      });
      hls.loadSource(hlsPlaylistUrl(props.path));
      hls.attachMedia(video);
      hlsMode.value = 'hls';
    } else if (video.canPlayType('application/vnd.apple.mpegurl')) {
      // Safari 原生 HLS：直接让 <video> 拉 m3u8。
      hlsMode.value = 'native-hls';
    } else {
      hlsMode.value = 'fallback';
    }
  } catch {
    if (viewerAlive && seq === hlsSeq) hlsMode.value = 'fallback';
  }
}

const mediaError = ref(false);
const mediaLoading = ref(props.kind === 'video' || props.kind === 'audio');
function onMediaReady() {
  mediaLoading.value = false;
}
function onMediaError() {
  mediaError.value = true;
  mediaLoading.value = false;
}

// 图片画廊：当前目录里所有图片，左右大幅滑动（或 PC 左右方向键）切上一张/
// 下一张。列表由 FilesView 传进来；单张调用（测试/兜底）退化为只有自己。
const imageList = computed<ViewerImage[]>(() =>
  props.images && props.images.length ? props.images : [{ path: props.path, name: props.name }],
);
const imageImgs = computed(() =>
  imageList.value.map((it) => ({ src: rawUrl(it.path), title: it.name, alt: it.name })),
);
const currentIndex = ref(props.imageIndex);
watch(
  () => props.imageIndex,
  (v) => {
    currentIndex.value = clampIndex(v ?? 0);
  },
);
function clampIndex(i: number): number {
  const max = Math.max(imageList.value.length - 1, 0);
  if (!Number.isFinite(i)) return 0;
  return Math.min(Math.max(Math.trunc(i), 0), max);
}
function goStep(delta: number) {
  const next = currentIndex.value + delta;
  if (next < 0 || next >= imageList.value.length) return;
  currentIndex.value = next;
}
function onIndexChange(_old: number, next: number) {
  currentIndex.value = clampIndex(next);
}

// 倍率判断与 moveDisabled 同步：
// vue-easy-lightbox 的拖动/滑动共用一套状态 —— moveDisabled=false 时
// 触摸拖动是"移动视角"（且不会触发它的切换）；moveDisabled=true 时
// 不拖动、只按 swipeTolerance 判定横向切换。未放大时必须为 true（否则
// 小幅滑动会把图片挪走），放大后改 false（滑动只看视角、不切换）。
function isImageZoomed(): boolean {
  if (typeof document === 'undefined') return false;
  const el = document.querySelector('.vel-img-wrapper') as HTMLElement | null;
  const tr = el?.style?.transform || '';
  const m = /scale\(([^,)]+)\)/.exec(tr);
  return m ? parseFloat(m[1]) > 1.05 : false;
}
const zoomed = ref(false);
let zoomObserver: MutationObserver | null = null;
function refreshZoomed() {
  const wasZoomed = zoomed.value;
  const now = isImageZoomed();
  zoomed.value = now;
  // 从放大回到 1 倍时库只改 scale，不平移归零（双击/双指缩小的图片会
  // 停在偏到一边的位置，之后滑动点不到图片）。点一下库自己的"适应
  // 窗口"按钮（resize=scale 1 + top/left 0）把视角复位。
  if (wasZoomed && !now) {
    const btn = document.querySelector('.toolbar-btn__resize') as HTMLElement | null;
    btn?.click();
  }
}
function startZoomWatch() {
  if (typeof document === 'undefined' || typeof MutationObserver === 'undefined') return;
  zoomObserver = new MutationObserver((muts) => {
    for (const m of muts) {
      const el = m.target as Element;
      if (el.classList?.contains('vel-img-wrapper')) {
        refreshZoomed();
        break;
      }
    }
  });
  zoomObserver.observe(document.body, { subtree: true, attributes: true, attributeFilter: ['style'] });
  refreshZoomed();
}

// PC 上等价于左右方向键：用捕获阶段先处理并拦下，避免灯箱自己的
// 方向键监听再切一次（会跳两张）。
function onImageKey(e: KeyboardEvent) {
  if (props.kind !== 'image') return;
  if (e.key === 'ArrowLeft') {
    e.preventDefault();
    e.stopPropagation();
    goStep(-1);
  } else if (e.key === 'ArrowRight') {
    e.preventDefault();
    e.stopPropagation();
    goStep(1);
  }
}
</script>

<template>
  <!-- 图片：灯箱自己就是全屏浮层与手势引擎 -->
  <VueEasyLightbox
    v-if="props.kind === 'image'"
    :imgs="imageImgs"
    :visible="true"
    :index="currentIndex"
    :loop="false"
    :move-disabled="!zoomed"
    :swipe-tolerance="80"
    @hide="emit('close')"
    @on-index-change="onIndexChange"
  />

  <div v-else class="fv" role="dialog" :aria-label="props.name">
    <div class="fv-main">
      <div class="fv-head">
        <div class="fv-name">
          <AppIcon :name="props.kind === 'video' ? 'video' : props.kind === 'audio' ? 'audio' : 'doc'" :size="17" />
          <span class="fv-title">{{ props.name }}</span>
          <span v-if="dirty" class="fv-dirty">未保存</span>
        </div>
        <div class="fv-actions">
          <template v-if="props.kind === 'text' && loaded">
            <button v-if="isMarkdown" class="fv-btn md-toggle" @click="renderMode = !renderMode">
              {{ renderMode ? '编辑' : '渲染' }}
            </button>
            <button class="fv-btn primary" :disabled="!dirty || saving" @click="save">
              {{ saving ? '保存中…' : '保存' }}
            </button>
          </template>
          <a class="fv-btn" :href="downloadUrl(props.path)" :download="props.name">下载</a>
          <button class="fv-btn icon" aria-label="关闭" @click="requestClose">
            <AppIcon name="close" :size="18" />
          </button>
        </div>
      </div>

      <div v-if="saveError" class="fv-err">{{ saveError }}</div>
      <div v-else-if="notice" class="fv-notice">{{ notice }}</div>

      <div
        v-if="props.kind === 'video' || props.kind === 'audio'"
        class="fv-stage"
        :class="{ audio: props.kind === 'audio' }"
      >
        <video
          v-if="props.kind === 'video' && !mediaError"
          ref="videoEl"
          class="fv-video"
          :src="mediaSrc"
          controls
          playsinline
          preload="metadata"
          @loadedmetadata="onMediaReady"
          @error="onMediaError"
        />
        <audio
          v-else-if="props.kind === 'audio' && !mediaError"
          class="fv-audio"
          :src="mediaSrc"
          controls
          preload="metadata"
          @loadedmetadata="onMediaReady"
          @error="onMediaError"
        />
        <div v-else class="fv-fallback">
          <p>{{ props.kind === 'audio' ? '浏览器无法播放这个音频格式（编码不受支持）。' : '浏览器无法播放这个视频格式（编码不受支持）。' }}</p>
          <a class="fv-btn primary" :href="downloadUrl(props.path)" :download="props.name">下载到本地播放</a>
        </div>
        <!-- 加载提示必须放在 v-if/v-else 链之后，插在中间会把 fallback 的
             v-else 抢到自己身上，视频正常时也会显示"无法播放"。 -->
        <div v-if="mediaLoading && !mediaError" class="fv-media-loading">正在加载…</div>
      </div>

      <div v-else class="fv-body">
        <div v-if="loading" class="fv-msg">加载中…</div>
        <div v-else-if="loadError" class="fv-fallback">
          <p class="fv-msg err">{{ loadError }}</p>
          <a class="fv-btn primary" :href="downloadUrl(props.path)" :download="props.name">下载文件</a>
        </div>
        <div v-else-if="loaded" class="fv-editor">
          <Codemirror
            v-show="!(isMarkdown && renderMode)"
            v-model="content"
            :extensions="extensions"
            :autofocus="true"
            :indent-with-tab="true"
            :tab-size="2"
            :style="{ height: '100%' }"
          />
          <div v-if="isMarkdown && renderMode" class="fv-markdown" v-html="renderedMarkdown"></div>
        </div>
      </div>
    </div>

    <div v-if="confirmDiscard" class="fv-mask" @click.self="confirmDiscard = false">
      <div class="fv-confirm">
        <p>有未保存的修改，确定放弃并关闭？</p>
        <div class="fv-cbtns">
          <button class="fv-btn" @click="confirmDiscard = false">继续编辑</button>
          <button class="fv-btn danger" @click="discardAndClose">放弃并关闭</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.fv {
  position: fixed;
  inset: 0;
  z-index: 210;
  background: var(--bg);
  display: flex;
  flex-direction: column;
  color: var(--text);
}
.fv-main {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  width: 100%;
  max-width: 1100px;
  margin: 0 auto;
}
.fv-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
}
.fv-name {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  font-size: 13px;
  font-weight: 600;
}
.fv-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.fv-dirty {
  flex-shrink: 0;
  font-size: 10px;
  font-weight: 500;
  color: var(--warn);
  border: 1px solid currentColor;
  border-radius: 10px;
  padding: 1px 7px;
}
.fv-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}
.fv-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  background: transparent;
  border: 1px solid var(--border);
  border-radius: 5px;
  color: var(--text-dim);
  font-size: 12px;
  padding: 7px 10px;
  cursor: pointer;
  text-decoration: none;
  white-space: nowrap;
  font-family: inherit;
}
.fv-btn:disabled {
  opacity: 0.45;
  cursor: default;
}
.fv-btn.primary {
  background: var(--accent);
  border-color: var(--accent);
  color: #fff;
  font-weight: 600;
}
.fv-btn.danger {
  color: var(--err);
  border-color: var(--err);
}
.fv-btn.icon {
  padding: 7px 8px;
  color: var(--text-mute);
}
.fv-err,
.fv-notice {
  padding: 6px 12px;
  font-size: 12px;
  border-bottom: 1px solid var(--border-soft);
  flex-shrink: 0;
}
.fv-err {
  color: var(--err);
}
.fv-notice {
  color: var(--accent);
}
.fv-body,
.fv-stage {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}
.fv-stage {
  position: relative;
  align-items: center;
  justify-content: center;
  background: #000;
  padding: 8px;
}
.fv-media-loading {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 13px;
  color: #ccc;
  pointer-events: none;
}
.fv-stage.audio {
  background: var(--bg-elev);
}
.fv-video {
  max-width: 100%;
  max-height: 100%;
  width: auto;
  height: auto;
  outline: none;
}
.fv-audio {
  width: min(560px, 100%);
  outline: none;
}
.fv-editor {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  /* 手机上留一点底边，避免最后一行贴在手势条上 */
  padding-bottom: env(safe-area-inset-bottom, 0);
}
.fv-markdown {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 14px 16px;
  font-size: 13px;
  line-height: 1.65;
  color: var(--text);
  word-break: break-word;
}
.fv-markdown :deep(h1),
.fv-markdown :deep(h2),
.fv-markdown :deep(h3),
.fv-markdown :deep(h4) {
  margin: 1em 0 0.5em;
  line-height: 1.3;
  font-weight: 600;
}
.fv-markdown :deep(h1) {
  font-size: 20px;
  border-bottom: 1px solid var(--border-soft);
  padding-bottom: 6px;
}
.fv-markdown :deep(h2) {
  font-size: 17px;
  border-bottom: 1px solid var(--border-soft);
  padding-bottom: 4px;
}
.fv-markdown :deep(h3) {
  font-size: 15px;
}
.fv-markdown :deep(p),
.fv-markdown :deep(ul),
.fv-markdown :deep(ol),
.fv-markdown :deep(blockquote),
.fv-markdown :deep(pre),
.fv-markdown :deep(table) {
  margin: 0.6em 0;
}
.fv-markdown :deep(ul),
.fv-markdown :deep(ol) {
  padding-left: 1.5em;
}
.fv-markdown :deep(blockquote) {
  padding-left: 10px;
  border-left: 3px solid var(--border);
  color: var(--text-dim);
}
.fv-markdown :deep(code) {
  font-family: ui-monospace, Menlo, Consolas, monospace;
  font-size: 12px;
  background: var(--card-2);
  border-radius: 4px;
  padding: 1px 5px;
}
.fv-markdown :deep(pre) {
  background: var(--card-2);
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  padding: 10px 12px;
  overflow-x: auto;
}
.fv-markdown :deep(pre code) {
  background: transparent;
  padding: 0;
  font-size: 12px;
}
.fv-markdown :deep(table) {
  border-collapse: collapse;
  display: block;
  overflow-x: auto;
}
.fv-markdown :deep(th),
.fv-markdown :deep(td) {
  border: 1px solid var(--border);
  padding: 5px 9px;
}
.fv-markdown :deep(img) {
  max-width: 100%;
  height: auto;
  border-radius: 6px;
}
.fv-markdown :deep(a) {
  color: var(--accent);
}
.fv-markdown :deep(hr) {
  border: none;
  border-top: 1px solid var(--border);
  margin: 1em 0;
}
.fv-editor :deep(.cm-editor) {
  height: 100%;
  font-size: 13px;
}
.fv-editor :deep(.cm-editor.cm-focused) {
  outline: none;
}
.fv-editor :deep(.cm-scroller) {
  font-family: ui-monospace, Menlo, Consolas, monospace;
  -webkit-overflow-scrolling: touch;
}
.fv-msg {
  padding: 28px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--text-dim);
}
.fv-msg.err {
  color: var(--err);
}
.fv-fallback {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  padding: 24px;
  text-align: center;
  font-size: 13px;
  color: var(--text-dim);
}
.fv-mask {
  position: fixed;
  inset: 0;
  z-index: 2;
  background: rgba(0, 0, 0, 0.55);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
}
.fv-confirm {
  background: var(--bg-elev);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 16px;
  width: min(360px, 92vw);
}
.fv-confirm p {
  font-size: 13px;
  color: var(--text);
  margin-bottom: 14px;
  line-height: 1.5;
}
.fv-cbtns {
  display: flex;
  gap: 8px;
  justify-content: flex-end;
}
@media (min-width: 768px) {
  .fv {
    background: rgba(0, 0, 0, 0.55);
    align-items: center;
    justify-content: center;
    padding: 24px;
  }
  .fv-main {
    flex: 0 1 auto;
    height: min(86vh, 900px);
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: 12px;
    overflow: hidden;
    box-shadow: var(--shadow);
  }
}
</style>
