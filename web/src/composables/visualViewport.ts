import { readonly, ref, onMounted, onUnmounted } from 'vue';

// 手机软键盘弹出时，不同浏览器的视口行为不一样：
//   · Chrome Android（默认 resizes-content）：window.innerHeight 直接变小，
//     整个 #app（--app-h）跟着变矮，布局自然避开键盘；
//   · iOS Safari / Chrome resizes-visual：布局视口高度不变，只有
//     visualViewport 变矮并可能带 offsetTop。fixed 定位到屏幕底部的控件会
//     被键盘盖住。
// 因此手机端终端用 visualViewport 的可见区域做浮层尺寸与位置：键盘顶在
// offsetTop + height 处，终端和小键盘都缩进可见区域内，就自动贴在键盘顶部。
export const KEYBOARD_MIN_PX = 120;

export interface VisualViewportLike {
  height: number;
  width: number;
  offsetTop?: number;
  offsetLeft?: number;
}

export interface ViewportInput {
  innerHeight: number;
  innerWidth: number;
  vv?: VisualViewportLike | null;
  /**
   * 无键盘时的基准可见高度。部分 Android 浏览器（resizes-content）键盘弹出时
   * window.innerHeight 会一起变矮，单看 innerHeight 与 visualViewport 的差值
   * 永远是 0；用记录下来的页面基准高度对比才能认出键盘弹出。
   * 省略时退回 innerHeight（保持纯函数旧行为）。
   */
  baselineHeight?: number;
}

export interface ViewportState {
  width: number;
  height: number;
  left: number;
  top: number;
  /** 键盘挡住的高度（布局视口底边与可见视口底边之差）。 */
  keyboardHeight: number;
  /** 差异足够大才认为是软键盘，而不是浏览器地址栏收起/展开。 */
  keyboardOpen: boolean;
}

export function viewportStateOf(input: ViewportInput): ViewportState {
  const innerH = Math.max(0, input.innerHeight || 0);
  const innerW = Math.max(0, input.innerWidth || 0);
  const height = input.vv && input.vv.height > 0 ? input.vv.height : innerH;
  const width = input.vv && input.vv.width > 0 ? input.vv.width : innerW;
  const top = Math.max(0, input.vv?.offsetTop ?? 0);
  const left = Math.max(0, input.vv?.offsetLeft ?? 0);
  const baseline = input.baselineHeight && input.baselineHeight > 0 ? input.baselineHeight : innerH;
  const keyboardHeight = Math.max(0, baseline - (top + height));
  return {
    width,
    height,
    left,
    top,
    keyboardHeight,
    keyboardOpen: keyboardHeight >= KEYBOARD_MIN_PX,
  };
}

// 页面进入后的基准高度与宽度（module 内保存，视图重挂载也不会把键盘高度
// 误当成新的基准）。宽度大幅变化（转屏）时重置基准。
let baseHeight = 0;
let baseWidth = 0;

function readViewport(): ViewportState {
  if (typeof window === 'undefined') {
    return { width: 0, height: 0, left: 0, top: 0, keyboardHeight: 0, keyboardOpen: false };
  }
  const vv = window.visualViewport;
  const innerHeight = window.innerHeight || 0;
  const innerWidth = window.innerWidth || 0;
  const vvLike = vv
    ? { height: vv.height, width: vv.width, offsetTop: vv.offsetTop, offsetLeft: vv.offsetLeft }
    : null;
  const width = vvLike && vvLike.width > 0 ? vvLike.width : innerWidth;
  const height = vvLike && vvLike.height > 0 ? vvLike.height : innerHeight;
  if (baseHeight <= 0 || Math.abs(width - baseWidth) > 50) {
    baseWidth = width;
    baseHeight = height;
  } else if (height > baseHeight) {
    // 地址栏收起等让可见高度变大：基准跟着抬高，别把差额误判成键盘。
    baseHeight = height;
  }
  return viewportStateOf({
    innerHeight,
    innerWidth,
    vv: vvLike,
    baselineHeight: baseHeight,
  });
}

/** 订阅可见视口变化（窗口缩放 / 旋转 / 软键盘弹出收起 / 视口滚动）。 */
export function useVisualViewport() {
  const viewport = ref<ViewportState>(readViewport());
  const update = () => {
    viewport.value = readViewport();
  };
  let vv: VisualViewport | null = null;
  onMounted(() => {
    update();
    if (typeof window === 'undefined') return;
    window.addEventListener('resize', update, { passive: true });
    window.addEventListener('orientationchange', update);
    vv = window.visualViewport ?? null;
    vv?.addEventListener('resize', update, { passive: true });
    vv?.addEventListener('scroll', update, { passive: true });
  });
  onUnmounted(() => {
    if (typeof window === 'undefined') return;
    window.removeEventListener('resize', update);
    window.removeEventListener('orientationchange', update);
    vv?.removeEventListener('resize', update);
    vv?.removeEventListener('scroll', update);
  });
  return { viewport: readonly(viewport) };
}
