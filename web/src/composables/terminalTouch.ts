// 触摸滑动 → 终端滚动。
//
// xterm.js 只处理鼠标滚轮事件，不会把 touchmove 当成滚动，所以手机上
// 在正在运行的 TUI（less/vim/htop/……）里滑动屏幕完全没反应。这里把
// 单指竖直滑动按字符行高切成若干“滚动步”，交给运行时合成滚轮事件
// （或普通缓冲区直接 scrollLines）。阈值判断放在纯函数里，便于对
// 方向、跨行累计、横向手势忽略等规则做单测。
export type ScrollDirection = -1 | 1;

export interface ScrollSample {
  /** +1 = 内容向下滚（看更新的内容）；-1 = 向上翻历史。 */
  direction: ScrollDirection;
  x: number;
  y: number;
}

export interface TouchScrollTracker {
  start(x: number, y: number): void;
  move(x: number, y: number): ScrollSample[];
  end(): boolean;
  cancel(): void;
  isDragging(): boolean;
}

export function createTouchScrollTracker(
  stepPx: () => number,
  opts: { slop?: number } = {},
): TouchScrollTracker {
  const slop = opts.slop ?? 6;
  let active = false;
  let dragging = false;
  let startX = 0;
  let startY = 0;
  let lastY = 0;
  let acc = 0;

  const reset = () => {
    active = false;
    dragging = false;
    acc = 0;
  };

  return {
    start(x, y) {
      active = true;
      dragging = false;
      startX = x;
      startY = y;
      lastY = y;
      acc = 0;
    },
    move(x, y) {
      if (!active) return [];
      if (!dragging) {
        const dx = x - startX;
        const dy = y - startY;
        if (Math.abs(dy) < slop || Math.abs(dy) <= Math.abs(dx)) return [];
        dragging = true;
        lastY = startY;
      }
      const dy = y - lastY;
      lastY = y;
      acc += dy;
      const step = Math.max(8, stepPx());
      const out: ScrollSample[] = [];
      while (Math.abs(acc) >= step) {
        const sign = acc > 0 ? 1 : -1;
        acc -= sign * step;
        // 手指向下划 = 看更早的历史 = 方向 -1（向上滚）；向上划反之。
        out.push({ direction: (-sign) as ScrollDirection, x, y });
      }
      return out;
    },
    end() {
      const was = dragging;
      reset();
      return was;
    },
    cancel: reset,
    isDragging: () => dragging,
  };
}

export interface TerminalTouchOptions {
  /** 每移动多少像素触发一“行”滚动，通常是终端行高。 */
  stepPx: () => number;
  onScroll: (sample: ScrollSample) => void;
}

/** 把触摸手势绑到元素上；返回卸载函数。 */
export function attachTouchScroll(el: HTMLElement, opts: TerminalTouchOptions): () => void {
  const tracker = createTouchScrollTracker(opts.stepPx);
  const onStart = (e: TouchEvent) => {
    if (e.touches.length !== 1) {
      tracker.cancel();
      return;
    }
    const t = e.touches[0];
    tracker.start(t.clientX, t.clientY);
  };
  const onMove = (e: TouchEvent) => {
    if (e.touches.length !== 1) return;
    const t = e.touches[0];
    const samples = tracker.move(t.clientX, t.clientY);
    if (tracker.isDragging()) {
      if (e.cancelable) e.preventDefault();
      e.stopPropagation();
    }
    for (const s of samples) opts.onScroll(s);
  };
  const onEnd = (e: TouchEvent) => {
    const moved = tracker.end();
    if (moved) {
      // 阻止滑动结束后浏览器补发一次 click 导致误触选择/聚焦。
      if (e.cancelable) e.preventDefault();
      e.stopPropagation();
    }
  };
  const onCancel = () => tracker.cancel();
  el.addEventListener('touchstart', onStart, { passive: true });
  el.addEventListener('touchmove', onMove, { passive: false });
  el.addEventListener('touchend', onEnd, { passive: false });
  el.addEventListener('touchcancel', onCancel, { passive: true });
  return () => {
    el.removeEventListener('touchstart', onStart);
    el.removeEventListener('touchmove', onMove);
    el.removeEventListener('touchend', onEnd);
    el.removeEventListener('touchcancel', onCancel);
  };
}
