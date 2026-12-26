<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue';
import AppIcon from '../AppIcon.vue';
import { iconFor, sizeLabel, mtimeLabel, hasThumbnail, thumbUrl } from '../../api/files';
import { acquireThumbSlot } from '../../composables/thumbQueue';
import type { FsEntry } from '../../api/files';

// 文件列表的一行。
//
// 点击行为分成两套，这是手机端文件管理最容易做错的地方：
//   · 行本体点击 = 进入目录（目录）/ 在线查看（文件）
//   · 左侧圆圈 = 勾选（唯一的多选入口）
// 手机端如果"单击即选中"，想查看文件就得双击或先选中再点按钮；
// 所以圆圈这个独立勾选目标必须存在，而行的其余区域都归"查看"。
const props = defineProps<{
  entry: FsEntry;
  selected: boolean;
  /** 完整路径（缩略图接口要它）；空串时不显示缩略图。 */
  path?: string;
  /** 剪切态（剪贴板里的 cut 项）：整行压暗："这东西要被移走了"。 */
  cut?: boolean;
}>();

const emit = defineEmits<{
  open: [entry: FsEntry];
  toggle: [entry: FsEntry];
  menu: [entry: FsEntry, x: number, y: number];
}>();

// 缩略图加载失败（没封面 / 没装 ffmpeg / 不支持的图片格式）就退回类型图标。
//
// 进入视口附近才申请加载名额：几百行的目录如果一挂载就全部发缩略图请求，
// 后端会同时解码几百张图/起一堆 ffmpeg，看起来就是打开目录一直加载。
const thumbFailed = ref(false);
const thumbSrc = ref('');
const thumbWrap = ref<HTMLElement | null>(null);
let observer: IntersectionObserver | null = null;
let cancelPending: (() => void) | null = null;
let releaseSlot: (() => void) | null = null;
let alive = true;
let loadSeq = 0;

const wantsThumb = () => !!props.path && hasThumbnail(props.entry) && !thumbFailed.value;

function releaseThumb() {
  if (cancelPending) {
    cancelPending();
    cancelPending = null;
  }
  if (releaseSlot) {
    releaseSlot();
    releaseSlot = null;
  }
}

function resetThumb() {
  loadSeq++;
  if (observer) {
    observer.disconnect();
    observer = null;
  }
  releaseThumb();
  thumbFailed.value = false;
  thumbSrc.value = '';
  if (wantsThumb()) observeThumb();
}

function loadThumb() {
  if (!wantsThumb() || thumbSrc.value) return;
  const seq = loadSeq;
  cancelPending = acquireThumbSlot((release) => {
    cancelPending = null;
    if (!alive || seq !== loadSeq || !wantsThumb()) {
      release();
      return;
    }
    releaseSlot = release;
    thumbSrc.value = thumbUrl(props.path || '');
  });
}

function observeThumb() {
  // 测试环境（happy-dom）没有 IntersectionObserver：直接按可见处理。
  if (typeof IntersectionObserver === 'undefined') {
    loadThumb();
    return;
  }
  observer = new IntersectionObserver(
    (entries) => {
      if (!entries.some((e) => e.isIntersecting)) return;
      if (observer) {
        observer.disconnect();
        observer = null;
      }
      loadThumb();
    },
    { rootMargin: '120px 0px' },
  );
  if (thumbWrap.value) observer.observe(thumbWrap.value);
}

function onThumbLoad() {
  if (releaseSlot) {
    const r = releaseSlot;
    releaseSlot = null;
    r();
  }
}

function onThumbError() {
  thumbFailed.value = true;
  thumbSrc.value = '';
  onThumbLoad();
}

onMounted(() => {
  alive = true;
  if (wantsThumb()) observeThumb();
});

onUnmounted(() => {
  alive = false;
  loadSeq++;
  if (observer) {
    observer.disconnect();
    observer = null;
  }
  releaseThumb();
});

watch(() => [props.path, props.entry.name, props.entry.mime], resetThumb);

// 长按阈值：与移动端惯例一致（~500ms）。太短会让普通点击误弹菜单,
// 太长则不像长按。
const LONG_PRESS_MS = 500;
// 手指移动超过这个距离就认定用户在滚动列表，不是在长按。没有这条,
// 滚动列表时每滑过一行都会弹一个菜单。
const MOVE_TOLERANCE = 10;

let pressTimer: ReturnType<typeof setTimeout> | null = null;
let longFired = false;
let startY = 0;

function clearPress() {
  if (pressTimer) clearTimeout(pressTimer);
  pressTimer = null;
}

// 卸载时也要清：长按后立刻切走页面（点开了菜单又跳转），定时器会在
// 组件销毁之后去 emit 一个已经没人听的菜单事件。
onUnmounted(clearPress);

function onPressStart(e: TouchEvent) {
  // 只在单指时启用长按：双指缩放不该弹菜单。
  if (e.touches.length !== 1) return;
  const t = e.touches[0];
  startY = t.clientY;
  longFired = false;
  pressTimer = setTimeout(() => {
    longFired = true;
    clearPress();
    emit('menu', props.entry, t.clientX, t.clientY);
  }, LONG_PRESS_MS);
}

function onPressMove(e: TouchEvent) {
  if (!pressTimer) return;
  const t = e.touches[0];
  if (!t) return;
  if (Math.abs(t.clientY - startY) > MOVE_TOLERANCE) clearPress();
}

function onClick() {
  // 长按弹菜单后，手指抬起还会附带一个 click：不能再打开文件，否则
  // "想弹菜单"变成"打开了文件"。
  if (longFired) {
    longFired = false;
    return;
  }
  emit('open', props.entry);
}

function onContextMenu(e: MouseEvent) {
  // 不拦住浏览器原生菜单，我们的菜单会叠在它下面。
  e.preventDefault();
  // 必须 stopPropagation：外层列表容器上挂着"空白处右键"的处理器,
  // 而事件会冒泡到它。少了这一行，右键文件会先弹文件菜单、随即被
  // 空白处菜单覆盖掉 —— 表现为"右键文件永远没有重命名和下载",
  // 而两个处理器单独看都完全正确。
  e.stopPropagation();
  emit('menu', props.entry, e.clientX, e.clientY);
}
</script>

<template>
  <div
    class="row"
    :class="{ sel: selected, cut }"
    role="button"
    @click="onClick"
    @contextmenu="onContextMenu"
    @touchstart.passive="onPressStart"
    @touchmove.passive="onPressMove"
    @touchend="clearPress"
    @touchcancel="clearPress"
  >
    <div
      class="chk"
      :class="{ on: selected }"
      role="checkbox"
      :aria-checked="selected"
      @click.stop="emit('toggle', entry)"
    >
      <span class="box"><AppIcon v-if="selected" name="check" :size="13" /></span>
    </div>
    <div ref="thumbWrap" class="thumbwrap">
      <img
        v-if="thumbSrc && !thumbFailed"
        class="thumb"
        :src="thumbSrc"
        alt=""
        draggable="false"
        @load="onThumbLoad"
        @error="onThumbError"
      />
      <AppIcon v-else class="ic" :name="iconFor(entry)" :size="20" />
    </div>
    <div class="nm">
      {{ entry.name }}
      <span v-if="entry.is_symlink" class="lnk">&rarr;</span>
    </div>
    <div class="sz">{{ entry.is_dir ? '' : sizeLabel(entry.size) }}</div>
    <div class="mt">{{ mtimeLabel(entry.mtime) }}</div>
  </div>
</template>

<style scoped>
.row {
  display: flex;
  align-items: center;
  gap: 10px;
  /* 左侧不留 padding：勾选区的命中矩形从行最左边（含空白边距）开始。 */
  padding: 4px 10px 4px 0;
  border-radius: 6px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}
.row.sel {
  background: var(--card-2);
}
.row.cut {
  opacity: 0.45;
}
/* 勾选命中区：行最左侧整块矩形（44x整行高，含上下左右空白），
   手机上不用精确戳 20px 小圆圈。负外边距让它贴到行边缘又不改变
   缩略图/文字的原有对齐。 */
.chk {
  align-self: stretch;
  width: 44px;
  flex-shrink: 0;
  margin: -4px -10px -4px 0;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}
.box {
  width: 20px;
  height: 20px;
  border: 1.5px solid var(--border);
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
}
.chk.on .box {
  background: var(--accent);
  border-color: var(--accent);
}
.thumbwrap {
  width: 32px;
  height: 32px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}
.thumb {
  width: 32px;
  height: 32px;
  object-fit: cover;
  border-radius: 6px;
  background: var(--card-2);
  display: block;
}
.ic {
  color: var(--text-dim);
}
.nm {
  flex: 1;
  min-width: 0;
  font-size: 13px;
  color: var(--text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.lnk {
  color: var(--text-mute);
  font-size: 11px;
}
.sz {
  width: 64px;
  flex-shrink: 0;
  text-align: right;
  font-size: 11px;
  color: var(--text-dim);
  font-variant-numeric: tabular-nums;
}
.mt {
  width: 96px;
  flex-shrink: 0;
  text-align: right;
  font-size: 11px;
  color: var(--text-mute);
  font-variant-numeric: tabular-nums;
}
</style>
