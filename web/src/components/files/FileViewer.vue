<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue';
import AppIcon from '../AppIcon.vue';
import { Codemirror } from 'vue-codemirror';
import { basicSetup } from 'codemirror';
import { oneDark } from '@codemirror/theme-one-dark';
import { LanguageDescription, type LanguageSupport } from '@codemirror/language';
import { languages } from '@codemirror/language-data';
import type { Extension } from '@codemirror/state';
import VueEasyLightbox from 'vue-easy-lightbox';
import { downloadUrl, rawUrl, readText, writeText } from '../../api/files';

// 在线查看 / 简单编辑（图片、视频、文本）。
//
// 四类内容各自用最合适的现成方案：
//   - 图片：vue-easy-lightbox（触屏双指缩放、拖动、旋转、PC 滚轮/键盘）
//   - 视频/音频：浏览器原生 <video>/<audio>（后端 ServeContent 已支持 Range 拖动）
//   - 文本：CodeMirror 6（行号、撤销重做、搜索、按文件名懒加载语法高亮）
//
// 这个组件只做编排与状态展示，不自己实现手势/编辑引擎。它被 FilesView
// 以异步组件方式加载：只有用户真的点了"查看"才把编辑器和灯箱拉下来，
// 不拖累文件页首屏。

const props = defineProps<{
  path: string;
  name: string;
  kind: 'image' | 'video' | 'audio' | 'text';
}>();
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

const dirty = computed(() => props.kind === 'text' && content.value !== original.value);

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
    if (desc) langSupport.value = await desc.load();
  } catch {
    langSupport.value = null;
  }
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
  window.addEventListener('keydown', onKey);
  if (props.kind === 'text') void loadText();
});
onUnmounted(() => {
  window.removeEventListener('keydown', onKey);
  if (noticeTimer) clearTimeout(noticeTimer);
});

// ---- 图片 / 视频 ----

const imageSrc = computed(() => rawUrl(props.path));
// 必须传数组：vue-easy-lightbox 的单个 Img 对象在当前版本不会触发加载。
const imageImgs = computed(() => [{ src: imageSrc.value, title: props.name, alt: props.name }]);
const mediaSrc = computed(() => rawUrl(props.path));
const mediaError = ref(false);
</script>

<template>
  <!-- 图片：灯箱自己就是全屏浮层与手势引擎 -->
  <VueEasyLightbox
    v-if="props.kind === 'image'"
    :imgs="imageImgs"
    :visible="true"
    @hide="emit('close')"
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
          class="fv-video"
          :src="mediaSrc"
          controls
          playsinline
          preload="metadata"
          @error="mediaError = true"
        />
        <audio
          v-else-if="props.kind === 'audio' && !mediaError"
          class="fv-audio"
          :src="mediaSrc"
          controls
          preload="metadata"
          @error="mediaError = true"
        />
        <div v-else class="fv-fallback">
          <p>{{ props.kind === 'audio' ? '浏览器无法播放这个音频格式（编码不受支持）。' : '浏览器无法播放这个视频格式（编码不受支持）。' }}</p>
          <a class="fv-btn primary" :href="downloadUrl(props.path)" :download="props.name">下载到本地播放</a>
        </div>
      </div>

      <div v-else class="fv-body">
        <div v-if="loading" class="fv-msg">加载中…</div>
        <div v-else-if="loadError" class="fv-fallback">
          <p class="fv-msg err">{{ loadError }}</p>
          <a class="fv-btn primary" :href="downloadUrl(props.path)" :download="props.name">下载文件</a>
        </div>
        <div v-else-if="loaded" class="fv-editor">
          <Codemirror
            v-model="content"
            :extensions="extensions"
            :autofocus="true"
            :indent-with-tab="true"
            :tab-size="2"
            :style="{ height: '100%' }"
          />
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
  align-items: center;
  justify-content: center;
  background: #000;
  padding: 8px;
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
  /* 手机上留一点底边，避免最后一行贴在手势条上 */
  padding-bottom: env(safe-area-inset-bottom, 0);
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
