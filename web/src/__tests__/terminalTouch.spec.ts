import { describe, expect, it } from 'vitest';
import { createTouchScrollTracker } from '../composables/terminalTouch';

describe('终端触摸滚动跟踪器', () => {
  it('小于阈值与横向滑动不触发滚动', () => {
    const t = createTouchScrollTracker(() => 20);
    t.start(100, 100);
    expect(t.move(100, 104)).toEqual([]);
    expect(t.isDragging()).toBe(false);
    // 横向主导：即使纵向位移超过 slop 也不算滚动
    t.start(100, 100);
    expect(t.move(160, 106)).toEqual([]);
    expect(t.isDragging()).toBe(false);
    expect(t.end()).toBe(false);
  });

  it('手指向下划 → 向上翻历史（direction = -1）', () => {
    const t = createTouchScrollTracker(() => 20);
    t.start(100, 100);
    expect(t.move(100, 110)).toEqual([]); // 进入拖拽但还不够一行
    const out = t.move(100, 125); // 累计 25px → 超过 20
    expect(out).toEqual([{ direction: -1, x: 100, y: 125 }]);
    expect(t.isDragging()).toBe(true);
    expect(t.end()).toBe(true);
  });

  it('手指向上划 → 向下滚（direction = +1），跨多行一次移动发多个步', () => {
    const t = createTouchScrollTracker(() => 20);
    t.start(100, 200);
    const out = t.move(100, 95); // 累计 -105px → 5 步
    expect(out).toHaveLength(5);
    expect(out.every((s) => s.direction === 1)).toBe(true);
  });

  it('回调按实际行高动态变化；取消重置状态', () => {
    let step = 20;
    const t = createTouchScrollTracker(() => step);
    t.start(0, 0);
    expect(t.move(0, 25)).toHaveLength(1);
    step = 40;
    expect(t.move(0, 75)).toHaveLength(1);
    t.cancel();
    expect(t.isDragging()).toBe(false);
    expect(t.move(0, 300)).toEqual([]);
  });

  it('反向滑动会扣回累计量', () => {
    const t = createTouchScrollTracker(() => 20);
    t.start(0, 100);
    t.move(0, 130); // 拖拽，累计 +30 → 发出 -1，余 10
    const out = t.move(0, 80); // 再 -50 → 累计 -40 → 发出 +1、+1
    expect(out.map((s) => s.direction)).toEqual([1, 1]);
  });
});
