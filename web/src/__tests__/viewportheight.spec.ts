import { describe, expect, it } from 'vitest';
import { usableHeight } from '../composables/viewportHeight';

// 桌面端最大化时，浏览器窗口外框可能压到任务栏所在的屏幕区域。
// 应用高度要按"窗口外框下沿 - 工作区下沿"的重叠量收回。
describe('usableHeight', () => {
  it('普通窗口直接用 innerHeight', () => {
    expect(
      usableHeight({
        innerHeight: 900, outerHeight: 940, outerWidth: 1200, screenY: 100,
        screenWidth: 1920, availWidth: 1920, screenHeight: 1080, availHeight: 1040,
      }),
    ).toBe(900);
  });

  it('普通最大化：窗口外框正好落在工作区内，不变', () => {
    expect(
      usableHeight({
        innerHeight: 940, outerHeight: 1040, outerWidth: 1920, screenY: 0,
        screenWidth: 1920, availWidth: 1920, screenHeight: 1080, availHeight: 1040,
      }),
    ).toBe(940);
  });

  it('最大化窗口外框越过工作区：按重叠量收回（内容区比工作区矮也算得对）', () => {
    // innerHeight 980 < availHeight 1040 —— 用 innerHeight > availHeight 判断会漏掉。
    expect(
      usableHeight({
        innerHeight: 980, outerHeight: 1080, outerWidth: 1920, screenY: 0,
        screenWidth: 1920, availWidth: 1920, screenHeight: 1080, availHeight: 1040,
      }),
    ).toBe(940);
  });

  it('全屏（无浏览器顶部栏）：同样按重叠收回', () => {
    expect(
      usableHeight({
        innerHeight: 1080, outerHeight: 1080, outerWidth: 1920, screenY: 0,
        screenWidth: 1920, availWidth: 1920, screenHeight: 1080, availHeight: 1040,
      }),
    ).toBe(1040);
  });

  it('Windows 任务栏自动隐藏（工作区等于整屏）：铺满整屏时预留默认任务栏高度', () => {
    expect(
      usableHeight({
        innerHeight: 980, outerHeight: 1080, outerWidth: 1920, screenY: 0,
        screenWidth: 1920, availWidth: 1920, screenHeight: 1080, availHeight: 1080,
        windows: true,
      }),
    ).toBe(932);
  });

  it('非 Windows 不预留自动隐藏任务栏', () => {
    expect(
      usableHeight({
        innerHeight: 980, outerHeight: 1080, outerWidth: 1920, screenY: 0,
        screenWidth: 1920, availWidth: 1920, screenHeight: 1080, availHeight: 1080,
      }),
    ).toBe(980);
  });

  it('无效高度返回 0，交给调用方忽略', () => {
    expect(
      usableHeight({
        innerHeight: 0, outerHeight: 0, screenY: 0, screenHeight: 0, availHeight: 0,
      }),
    ).toBe(0);
  });
});
