// 应用可见高度：桌面端最大化/全屏时，浏览器窗口可能压到任务栏所在的屏幕
// 区域（窗口外框下沿越过系统工作区下沿），而 100%/innerHeight 只表示
// 内容区高度 —— 最下面一条就会画到任务栏后面。
//
// 用几何关系算重叠：窗口外框下沿 - 工作区下沿。重叠多少，可见高度就减多少。
// 注意不能用 innerHeight > availHeight 判断：浏览器顶部还有标签栏/地址栏，
// 内容区高度本来就比工作区矮，即使窗口压住任务栏也可能看不出来。
export interface ViewportMetrics {
  innerHeight: number;
  outerHeight: number;
  outerWidth?: number;
  screenY: number;
  availTop?: number;
  screenWidth?: number;
  availWidth?: number;
  screenHeight: number;
  availHeight: number;
  /** 是否 Windows：无预留工作区时（任务栏自动隐藏）按默认任务栏高度预留。 */
  windows?: boolean;
}

// Windows 11 默认任务栏高度（DIP/CSS px，随系统缩放一起按 DIP 计）；Win10 为 40。
const WIN_TASKBAR = 48;

export function usableHeight(m: ViewportMetrics): number {
  if (!(m.innerHeight > 0)) return 0;

  const availTop = m.availTop ?? 0;
  const workBottom = availTop + m.availHeight;
  const winBottom = m.screenY + (m.outerHeight || m.innerHeight);
  const overlap = Math.max(0, winBottom - workBottom);
  if (m.availHeight > 0 && overlap > 0) {
    return Math.max(120, m.innerHeight - overlap);
  }

  // 任务栏设置了自动隐藏时，系统工作区就是整屏（availHeight == screenHeight），
  // 上面的重叠为 0；但任务栏滑出后仍然会盖住最底一条。此时窗口铺满整屏
  // 就预留一条默认任务栏高度，别让底部控件被任务栏压住。
  const screenH = m.screenHeight || 0;
  if (
    m.windows &&
    screenH > 0 &&
    m.availHeight >= screenH &&
    m.screenY + (m.outerHeight || m.innerHeight) >= screenH - 1 &&
    (m.availWidth ?? 0) > 0 &&
    (m.outerWidth ?? 0) >= (m.availWidth ?? 0) - 1
  ) {
    return Math.max(120, m.innerHeight - WIN_TASKBAR);
  }

  return m.innerHeight;
}

/** 把可见高度写到 CSS 变量 --app-h 上（app 生命周期内只需调用一次）。 */
export function bindAppHeight(): () => void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return () => {};
  const root = document.documentElement;
  const apply = () => {
    const scr = window.screen as Screen & { availLeft?: number; availTop?: number };
    const nav = window.navigator as Navigator & { userAgentData?: { platform?: string } };
    const platform = nav.userAgentData?.platform || nav.platform || '';
    const h = usableHeight({
      innerHeight: window.innerHeight || root.clientHeight || 0,
      outerHeight: window.outerHeight || 0,
      outerWidth: window.outerWidth || 0,
      screenY: window.screenY || 0,
      availTop: scr?.availTop ?? 0,
      screenWidth: scr?.width ?? 0,
      availWidth: scr?.availWidth ?? 0,
      screenHeight: scr?.height ?? 0,
      availHeight: scr?.availHeight ?? 0,
      windows: /win/i.test(platform),
    });
    if (h > 0) root.style.setProperty('--app-h', `${Math.round(h)}px`);
  };
  apply();
  window.addEventListener('resize', apply, { passive: true });
  window.addEventListener('orientationchange', apply);
  return () => {
    window.removeEventListener('resize', apply);
    window.removeEventListener('orientationchange', apply);
  };
}
