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
    releases[1]();
    expect(started).toEqual([0, 1, 2, 3, 4, 5]);
    for (const release of releases) release();
  });

  it('释放后名额归零：之后的新一批缩略图仍能并发加载（不能泄漏名额）', () => {
    const released: Array<() => void> = [];
    for (let i = 0; i < 10; i++) {
      acquireThumbSlot((release) => released.push(release));
    }
    expect(released).toHaveLength(4);
    // 逐个完成会不断唤醒排队者，直到全部 10 个都拿到过名额。
    let done = 0;
    while (done < released.length) {
      released[done]();
      done++;
    }
    expect(released).toHaveLength(10);
    for (let i = 4; i < 10; i++) released[i]();

    // 全部结束后必须能重新拿到完整 4 个并发名额。
    const next: number[] = [];
    const nextReleases: Array<() => void> = [];
    for (let i = 0; i < 4; i++) {
      acquireThumbSlot((release) => {
        next.push(i);
        nextReleases.push(release);
      });
    }
    expect(next).toEqual([0, 1, 2, 3]);
    nextReleases.forEach((r) => r());
  });

  it('排队中取消的申请不会占名额', () => {
    const released: Array<() => void> = [];
    const cancels: Array<() => void> = [];
    for (let i = 0; i < 6; i++) {
      cancels.push(acquireThumbSlot((release) => released.push(release)));
    }
    cancels[4]();
    cancels[5]();
    released[0]();
    released[1]();
    released[2]();
    released[3]();
    expect(released).toHaveLength(4); // 后两个已取消，不应被启动
    // 名额全部归还，新申请应立即获得名额。
    let got = false;
    acquireThumbSlot(() => (got = true));
    expect(got).toBe(true);
  });
});
