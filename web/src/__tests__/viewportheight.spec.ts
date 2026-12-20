import { describe, expect, it } from 'vitest';
import { usableHeight } from '../composables/viewportHeight';

// 桌面端最大化时，有些窗口实现会把浏览器窗口铺到任务栏下面（innerHeight
// 等于整屏高度）。应用高度要收回系统报告的工作区，最底一条才不会被任务栏盖住。
describe('usableHeight', () => {
  it('普通窗口直接用 innerHeight', () => {
    expect(
      usableHeight({ innerHeight: 900, outerHeight: 940, screenHeight: 1080, availHeight: 1040 }),
    ).toBe(900);
  });

  it('普通最大化：innerHeight 已小于工作区，不变', () => {
    expect(
      usableHeight({ innerHeight: 940, outerHeight: 1040, screenHeight: 1080, availHeight: 1040 }),
    ).toBe(940);
  });

  it('窗口铺满整屏越过任务栏：夹到 availHeight', () => {
    expect(
      usableHeight({ innerHeight: 1080, outerHeight: 1080, screenHeight: 1080, availHeight: 1040 }),
    ).toBe(1040);
  });

  it('无任务栏（screenHeight == availHeight）不被夹', () => {
    expect(
      usableHeight({ innerHeight: 1080, outerHeight: 1080, screenHeight: 1080, availHeight: 1080 }),
    ).toBe(1080);
  });

  it('无效高度返回 0，交给调用方忽略', () => {
    expect(usableHeight({ innerHeight: 0, outerHeight: 0, screenHeight: 0, availHeight: 0 })).toBe(0);
  });
});
