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
  const keyboardHeight = Math.max(0, innerH - (top + height));
  return {
    width,
    height,
    left,
    top,
    keyboardHeight,
    keyboardOpen: keyboardHeight >= KEYBOARD_MIN_PX,
  };
}

function readViewport(): ViewportState {
  if (typeof window === 'undefined') {
    return { width: 0, height: 0, left: 0, top: 0, keyboardHeight: 0, keyboardOpen: false };
  }
  const vv = window.visualViewport;
  return viewportStateOf({
    innerHeight: window.innerHeight || 0,
    innerWidth: window.innerWidth || 0,
    vv: vv
      ? { height: vv.height, width: vv.width, offsetTop: vv.offsetTop, offsetLeft: vv.offsetLeft }
      : null,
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
