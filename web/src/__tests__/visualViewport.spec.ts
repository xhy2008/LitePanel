import { describe, expect, it } from 'vitest';
import { viewportStateOf } from '../composables/visualViewport';

describe('可见视口与软键盘判定', () => {
  it('没有 visualViewport 时退回窗口尺寸', () => {
    expect(
      viewportStateOf({ innerHeight: 800, innerWidth: 390, vv: null }),
    ).toEqual({ width: 390, height: 800, left: 0, top: 0, keyboardHeight: 0, keyboardOpen: false });
  });

  it('地址栏造成的小幅变矮不算键盘', () => {
    const s = viewportStateOf({
      innerHeight: 800,
      innerWidth: 390,
      vv: { height: 740, width: 390, offsetTop: 0, offsetLeft: 0 },
    });
    expect(s.keyboardOpen).toBe(false);
    expect(s.keyboardHeight).toBe(60);
    expect(s.height).toBe(740);
  });

  it('visualViewport 明显变矮 → 键盘弹出，位置/高度跟随可见区域', () => {
    const s = viewportStateOf({
      innerHeight: 800,
      innerWidth: 390,
      vv: { height: 420, width: 390, offsetTop: 24, offsetLeft: 0 },
    });
    expect(s.keyboardOpen).toBe(true);
    expect(s.keyboardHeight).toBe(356); // 800 - (24 + 420)
    expect(s.height).toBe(420);
    expect(s.top).toBe(24);
  });

  it('resizes-content（innerHeight 一起变矮）也能得到正确高度', () => {
    const s = viewportStateOf({
      innerHeight: 430,
      innerWidth: 390,
      vv: { height: 430, width: 390, offsetTop: 0, offsetLeft: 0 },
    });
    expect(s.keyboardOpen).toBe(false);
    expect(s.height).toBe(430);
  });

  it('resizes-content 键盘弹出：对比无键盘基准高度仍能识别键盘', () => {
    const s = viewportStateOf({
      innerHeight: 430,
      innerWidth: 390,
      vv: { height: 430, width: 390, offsetTop: 0, offsetLeft: 0 },
      baselineHeight: 844,
    });
    expect(s.keyboardOpen).toBe(true);
    expect(s.keyboardHeight).toBe(414);
    expect(s.height).toBe(430);
  });

  it('地址栏收起带来的高度增加不会误判成键盘', () => {
    const s = viewportStateOf({
      innerHeight: 844,
      innerWidth: 390,
      vv: { height: 780, width: 390, offsetTop: 0, offsetLeft: 0 },
      baselineHeight: 844,
    });
    expect(s.keyboardOpen).toBe(false);
    expect(s.keyboardHeight).toBe(64);
  });
});
