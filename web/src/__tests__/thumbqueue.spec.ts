import { describe, it, expect } from 'vitest';
import { acquireThumbSlot } from '../composables/thumbQueue';

describe('thumbQueue', () => {
  it('最多同时 4 个，释放后继续；排队期间可取消', () => {
    const started: number[] = [];
    const releases: Array<() => void> = [];
    const cancels: Array<() => void> = [];
    for (let i = 0; i < 6; i++) {
      cancels.push(
        acquireThumbSlot((release) => {
          started.push(i);
          releases.push(release);
        }),
      );
    }
    expect(started).toEqual([0, 1, 2, 3]);
    releases[0]();
    expect(started).toEqual([0, 1, 2, 3, 4]);
    cancels[5]();
    releases[1]();
    expect(started).toEqual([0, 1, 2, 3, 4]);
    // 收尾，避免模块级 active 计数影响后续测试。
    releases.slice(2).forEach((release) => release());
  });
});
