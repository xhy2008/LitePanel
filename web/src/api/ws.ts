// 单连接多路复用（设计 15 节）：一条 WS 承载全部频道，
// 断线指数退避重连，重连后重放订阅并带 last_seq 请求补帧。
import { decodeTermFrame, encodeTermFrame } from './wsFrame';

export type WsStatus = 'connecting' | 'online' | 'offline';

export interface WsOptions {
  url: () => string;
  baseDelay?: number;
  maxDelay?: number;
  /** 心跳间隔（默认 25s，设计 15 节）。 */
  heartbeatMs?: number;
  /** 多久收不到**任何**帧就判连接已死（默认 45s）。 */
  silenceMs?: number;
  onStatus?: (s: WsStatus) => void;
}

type Handler = (data: any, seq: number) => void;
type BinHandler = (payload: Uint8Array) => void;

interface ControlFrame {
  ch: string;
  t: string;
  seq?: number;
  d?: unknown;
}

interface Sub {
  lastSeq: number;
  handlers: Set<Handler>;
  binHandlers: Set<BinHandler>;
}

export function createWsClient(opts: WsOptions) {
  const baseDelay = opts.baseDelay ?? 1000;
  const maxDelay = opts.maxDelay ?? 30_000;
  const heartbeatMs = opts.heartbeatMs ?? 25_000;
  const silenceMs = opts.silenceMs ?? 45_000;
  const subs = new Map<string, Sub>();

  let sock: WebSocket | null = null;
  let attempt = 0;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let closedByUs = false;
  // 心跳与看门狗。半开连接上服务端的 ping 会写进黑洞，浏览器这边
  // 既收不到 close 也收不到任何帧 —— 只有"自己发、等回音"才判得出来。
  let hbTimer: ReturnType<typeof setInterval> | null = null;
  let watchdog: ReturnType<typeof setTimeout> | null = null;
  let status: WsStatus = 'offline';
  const statusHandlers = new Set<(s: WsStatus) => void>();

  function setStatus(s: WsStatus) {
    if (status === s) return;
    status = s;
    opts.onStatus?.(s);
    for (const h of statusHandlers) h(s);
  }

  function subOf(ch: string): Sub {
    let s = subs.get(ch);
    if (!s) {
      s = { lastSeq: 0, handlers: new Set(), binHandlers: new Set() };
      subs.set(ch, s);
    }
    return s;
  }

  function isOpen(): boolean {
    return !!sock && sock.readyState === WebSocket.OPEN;
  }

  function sendControl(f: ControlFrame) {
    if (!isOpen()) return;
    sock!.send(JSON.stringify(f));
  }

  function flushSubs() {
    for (const [ch, s] of subs) {
      // 带上 last_seq，让服务端补发断线期间漏掉的帧（设计 15 节）。
      sendControl({ ch, t: 'sub', last_seq: s.lastSeq || undefined } as ControlFrame);
    }
  }

  function stopHeartbeat() {
    if (hbTimer) clearInterval(hbTimer);
    hbTimer = null;
    if (watchdog) clearTimeout(watchdog);
    watchdog = null;
  }

  // armWatchdog 每收到一帧就重新计时。到点还没动静 = 连接已死：
  // 主动 close（浏览器会派发 close 事件）走正常重连路径。
  function armWatchdog() {
    if (watchdog) clearTimeout(watchdog);
    watchdog = setTimeout(() => {
      watchdog = null;
      if (isHidden()) {
        // 后台不判死：隐藏页的定时器被节流到每分钟一次，判据本身就失真
        // （心跳 25s 会比看门狗 45s 更晚到，健康连接会被误杀）。
        armWatchdog();
        return;
      }
      // 直接 close 而不是只改状态：我们要让浏览器释放那条死连接，
      // 否则下一个请求还会被塞进同一个黑洞。
      sock?.close();
    }, silenceMs);
  }

  // 页面不可见时**不起心跳、不跑看门狗**。
  //
  // 两个理由，缺一个都不该这么写：
  //   · 隐藏标签页的定时器会被 Chrome 节流到每分钟一次，而看门狗（45s）
  //     比心跳（25s）短 —— 不区别对待的话，一个完全健康的连接会在后台
  //     每分钟被误判"死了"并重连一次。
  //   · 没人看的时候把无线电叫醒去发心跳，纯属拿手机电池换一个没人读的
  //     pong。回来时 wake() 会先验活，该断的立刻断。
  function isHidden(): boolean {
    return typeof document !== 'undefined' && document.visibilityState === 'hidden';
  }

  function startHeartbeat() {
    stopHeartbeat();
    if (isHidden()) return;
    armWatchdog();
    hbTimer = setInterval(() => {
      // 后台只保留一个空转的节拍：不发 ping（省无线电），也不停表 ——
      // 回来时 wake() 会重排一次并立刻验活，停表反而让恢复路径多一个分支。
      if (isHidden()) return;
      sendControl({ t: 'ping' } as ControlFrame);
    }, heartbeatMs);
  }

  function scheduleReconnect() {
    if (closedByUs || timer) return;
    const delay = Math.min(maxDelay, baseDelay * 2 ** attempt);
    attempt += 1;
    timer = setTimeout(() => {
      timer = null;
      connect();
    }, delay);
  }

  function connect() {
    setStatus('connecting');
    const ws = new WebSocket(opts.url());
    ws.binaryType = 'arraybuffer';
    sock = ws;

    ws.addEventListener('open', () => {
      attempt = 0;
      setStatus('online');
      startHeartbeat();
      flushSubs();
    });

    ws.addEventListener('close', () => {
      stopHeartbeat();
      if (sock === ws) sock = null;
      setStatus('offline');
      scheduleReconnect();
    });

    ws.addEventListener('message', (ev: MessageEvent) => {
      armWatchdog();
      if (typeof ev.data === 'string') {
        onText(ev.data);
        return;
      }
      onBinary(new Uint8Array(ev.data as ArrayBuffer));
    });
  }

  function onText(raw: string) {
    let f: ControlFrame;
    try {
      f = JSON.parse(raw) as ControlFrame;
    } catch {
      return; // 坏帧直接忽略，不打断连接
    }
    if (f.t !== 'data') return; // err 帧等由调用方按需处理
    const s = subs.get(f.ch);
    if (!s) return;
    if (typeof f.seq === 'number') s.lastSeq = f.seq;
    for (const h of [...s.handlers]) h(f.d, f.seq ?? 0);
  }

  function onBinary(raw: Uint8Array) {
    const decoded = decodeTermFrame(raw);
    if (!decoded) return;
    const s = subs.get(decoded.channel);
    if (!s) return;
    for (const h of [...s.binHandlers]) h(decoded.payload);
  }

  function subscribe(ch: string, h: Handler) {
    const s = subOf(ch);
    const first = s.handlers.size === 0 && s.binHandlers.size === 0;
    s.handlers.add(h);
    if (first) sendControl({ ch, t: 'sub' });
    return () => unsubscribe(ch, h);
  }

  function subscribeTerm(ch: string, h: BinHandler) {
    const s = subOf(ch);
    const first = s.handlers.size === 0 && s.binHandlers.size === 0;
    s.binHandlers.add(h);
    if (first) sendControl({ ch, t: 'sub' });
    return () => unsubscribeTerm(ch, h);
  }

  // 只有该频道最后一个订阅者退出时才真的发 unsub，
  // 否则会让后端订阅计数抖动，误停 metrics 采集（D6）。
  function unsubscribe(ch: string, h: Handler) {
    const s = subs.get(ch);
    if (!s) return;
    s.handlers.delete(h);
    if (s.handlers.size === 0 && s.binHandlers.size === 0) {
      subs.delete(ch);
      sendControl({ ch, t: 'unsub' });
    }
  }

  function unsubscribeTerm(ch: string, h: BinHandler) {
    const s = subs.get(ch);
    if (!s) return;
    s.binHandlers.delete(h);
    if (s.handlers.size === 0 && s.binHandlers.size === 0) {
      subs.delete(ch);
      sendControl({ ch, t: 'unsub' });
    }
  }

  function sendTerm(ch: string, payload: Uint8Array) {
    if (!isOpen()) {
      // 终端键入静默丢失比报错更难排查，必须显式失败。
      throw new Error('ws: 未连接，无法发送终端输入');
    }
    sock!.send(encodeTermFrame(ch, payload));
  }

  function close() {
    closedByUs = true;
    stopHeartbeat();
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    sock?.close();
    sock = null;
  }

  // wake 在"页面重新可见 / 网络恢复"时被调用。
  //
  // 用户切回来时最长会被退避拖 30 秒，而这 30 秒里面板看起来一切正常
  // 却什么都不更新。这里做两件事：连接没了就**立刻**重连（不等退避）；
  // 连接还在就先发一个 ping 验活，把死连接从"看起来在线"里揪出来。
  function wake() {
    if (closedByUs) return;
    if (!isOpen()) {
      if (timer) {
        clearTimeout(timer);
        timer = null;
      }
      attempt = 0;
      connect();
      return;
    }
    attempt = 0;
    // 重排心跳与看门狗：后台期间它们的节拍可能已被节流得七零八落。
    startHeartbeat();
    sendControl({ t: 'ping' } as ControlFrame);
  }

  connect();

  return {
    wake,
    subscribe,
    subscribeTerm,
    unsubscribe,
    unsubscribeTerm,
    sendTerm,
    sendControl,
    close,
    onStatus(h: (s: string) => void) {
      // 立即发射当前状态
      h(status);
      statusHandlers.add(h as (s: WsStatus) => void);
      return () => statusHandlers.delete(h as (s: WsStatus) => void);
    },
    get status() {
      return status;
    },
    isOpen,
  };
}

export type WsClient = ReturnType<typeof createWsClient>;

let singleton: WsClient | null = null;

/** 浏览器默认实例：与页面同源，路径 /ws。 */
export function ws(): WsClient {
  if (!singleton) {
    singleton = createWsClient({
      url: () => `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/ws`,
    });
    attachWakeListeners(singleton);
  }
  return singleton;
}

/**
 * 把"页面重新可见 / 网络恢复 / bfcache 恢复"接到 wake 上。
 *
 * 为什么挂在单例层而不在 createWsClient 里：工厂是纯传输层，谁 create 谁
 * 负责生命周期；监听 document/window 是一次**全局副作用**，放进工厂会让
 * 每个测试实例都在页面上挂一个监听，连带把彼此的断言搅乱（谁都没想到
 * 第二个客户端也在响应 visibilitychange）。
 */
function attachWakeListeners(c: WsClient) {
  const onVisible = () => {
    // 只在"变可见"这一刻行动：隐藏时也重连等于把手机的无线电叫醒。
    if (typeof document !== 'undefined' && document.visibilityState === 'visible') c.wake();
  };
  document.addEventListener('visibilitychange', onVisible);
  // online 覆盖换网/掉线重连；pageshow 覆盖 bfcache 恢复（那条路径不触发
  // visibilitychange）。两者都只是"可能已经变了"的提示，wake 自己会验活。
  window.addEventListener('online', c.wake);
  window.addEventListener('pageshow', c.wake);
}

/**
 * 拿浏览器默认实例；环境里没有 WebSocket（SSR、测试）或创建失败时返回 null。
 * WS 是增强项：拿不到时面板必须照常可用（HTTP 拉列表、手动刷新日志），
 * 而不是整块视图跟着抛异常白屏。
 */
export function tryWs(): WsClient | null {
  try {
    return ws();
  } catch {
    return null;
  }
}

export function closeWs() {
  singleton?.close();
  singleton = null;
}
