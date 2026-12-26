// 缩略图共享并发闸门。
//
// 目录里几百张图片/视频时，每行一进入懒加载的预取范围就会同时发请求：
// 后端要为每张图解码缩放、为每个视频起 ffmpeg，请求一多就排队几分钟，
// 整个文件页看起来一直在加载。这里把同时进行的缩略图请求限制在 4 个，
// 列表行按需排队，滚到哪加载到哪。
const MAX_ACTIVE = 4;

interface Waiter {
  canceled: boolean;
  start: () => void;
}

let active = 0;
const waiters: Waiter[] = [];

function releaseFactory(): () => void {
  let released = false;
  return () => {
    if (released) return;
    released = true;
    active--;
    pump();
  };
}

function pump() {
  while (active < MAX_ACTIVE && waiters.length) {
    const w = waiters.shift()!;
    if (w.canceled) continue;
    // w.start() 内部负责 active++；这里不能再加一次，否则每唤醒一个
    // 排队者就多占一个永久名额，几轮之后名额泄漏光，后面的图片全卡住。
    w.start();
  }
}

/**
 * 申请一个缩略图加载名额。有空位时同步回调 onGrant（组件可立即渲染
 * <img src>），否则排队；返回的函数用于取消尚未获得名额的申请。
 * onGrant 收到 release，在图片 load/error 或组件卸载时调用一次即可。
 */
export function acquireThumbSlot(onGrant: (release: () => void) => void): () => void {
  const w: Waiter = {
    canceled: false,
    start: () => {
      active++;
      onGrant(releaseFactory());
    },
  };
  if (active < MAX_ACTIVE) {
    w.start();
    return () => {};
  }
  waiters.push(w);
  return () => {
    w.canceled = true;
  };
}
