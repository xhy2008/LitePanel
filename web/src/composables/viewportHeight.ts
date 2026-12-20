// 应用可见高度：桌面端某些窗口管理器/浏览器在"最大化"时会把窗口铺到整块
// 屏幕（含任务栏那一条），于是 100%/100vh 会把界面最下面一条画到任务栏后面。
// 这里按系统报告的工作区（screen.availHeight）把高度收回任务栏之上；
// 普通窗口与普通最大化里 innerHeight 本来就小于工作区，结果不变。
export interface ViewportMetrics {
  innerHeight: number;
  outerHeight: number;
  screenHeight: number;
  availHeight: number;
}

export function usableHeight(m: ViewportMetrics): number {
  if (!(m.innerHeight > 0)) return 0;
  const coversTaskbar =
    m.availHeight > 0 &&
    m.screenHeight > m.availHeight &&
    m.outerHeight >= m.screenHeight - 1 &&
    m.innerHeight > m.availHeight;
  return coversTaskbar ? m.availHeight : m.innerHeight;
}

/** 把可见高度写到 CSS 变量 --app-h 上（app 生命周期内只需调用一次）。 */
export function bindAppHeight(): () => void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return () => {};
  const root = document.documentElement;
  const apply = () => {
    const h = usableHeight({
      innerHeight: window.innerHeight || root.clientHeight || 0,
      outerHeight: window.outerHeight || 0,
      screenHeight: window.screen?.height ?? 0,
      availHeight: window.screen?.availHeight ?? 0,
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
