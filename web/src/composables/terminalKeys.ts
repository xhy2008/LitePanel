// 手机终端小键盘的按键编码。
//
// 不能写死成 "只发字节"：方向键 / Home / End 在 vim、less 这类全屏程序
// 打开 DECCKM（application cursor keys）后必须发 SS3（ESC O A）而不是
// CSI（ESC [ A），否则程序收不到；带 Ctrl/Alt 的箭头又必须用带修饰参数
// 的 CSI 序列（ESC [ 1;5A 等）。xterm 自己键盘路径就是这套规则，这里
// 按同样规则拼出来，不依赖 DOM 合成事件（手机软键盘不会触发真实 keydown）。
export type SpecialKey =
  | 'esc'
  | 'tab'
  | 'ctrl'
  | 'alt'
  | 'home'
  | 'end'
  | 'pgup'
  | 'pgdn'
  | 'left'
  | 'up'
  | 'down'
  | 'right'
  | 'slash'
  | 'dash';

export interface KeyModifiers {
  ctrl: boolean;
  alt: boolean;
}

export const NO_MODS: KeyModifiers = { ctrl: false, alt: false };

/** xterm 的 CSI 修饰参数：1 + shift(1) + alt(2) + ctrl(4)。小键盘没有 Shift。 */
export function modifierParam(mods: KeyModifiers): number {
  return 1 + (mods.alt ? 2 : 0) + (mods.ctrl ? 4 : 0);
}

/** Ctrl 与一个可打印字符组合后的控制字节。 */
export function ctrlChar(ch: string): string {
  if (!ch) return ch;
  const code = ch.charCodeAt(0);
  if (code >= 97 && code <= 122) return String.fromCharCode(code - 96); // a-z -> 1-26
  if (code >= 64 && code <= 95) return String.fromCharCode(code - 64); // @A-Z[\]^_
  if (ch === ' ') return '\x00';
  if (ch === '?') return '\x7f';
  if (ch === '/' || ch === '-') return '\x1f';
  return ch;
}

/** 给普通文本（软键盘输入或有字面的小键盘键）套用 sticky Ctrl/Alt。 */
export function applyKeyModifiers(text: string, mods: KeyModifiers): string {
  if (!text) return text;
  let out = text;
  if (mods.ctrl) {
    if (out.length === 1) out = ctrlChar(out);
  }
  if (mods.alt) out = '\x1b' + out;
  return out;
}

export interface EncodeOptions {
  /** xterm.modes.applicationCursorKeysMode（DECCKM）。 */
  applicationCursorKeys?: boolean;
}

export function encodeSpecialKey(
  key: SpecialKey,
  mods: KeyModifiers = NO_MODS,
  opts: EncodeOptions = {},
): string {
  const hasMod = mods.ctrl || mods.alt;
  const m = modifierParam(mods);
  const app = !!opts.applicationCursorKeys;
  switch (key) {
    case 'ctrl':
    case 'alt':
      return '';
    case 'esc':
      return applyKeyModifiers('\x1b', { ctrl: false, alt: mods.alt });
    case 'tab':
      return applyKeyModifiers('\t', { ctrl: false, alt: mods.alt });
    case 'slash':
      return applyKeyModifiers('/', mods);
    case 'dash':
      return applyKeyModifiers('-', mods);
    case 'left':
    case 'up':
    case 'down':
    case 'right': {
      const final = key === 'left' ? 'D' : key === 'up' ? 'A' : key === 'down' ? 'B' : 'C';
      if (hasMod) return `\x1b[1;${m}${final}`;
      return `\x1b${app ? 'O' : '['}${final}`;
    }
    case 'home':
    case 'end': {
      const final = key === 'home' ? 'H' : 'F';
      if (hasMod) return `\x1b[1;${m}${final}`;
      return `\x1b${app ? 'O' : '['}${final}`;
    }
    case 'pgup':
      return hasMod ? `\x1b[5;${m}~` : '\x1b[5~';
    case 'pgdn':
      return hasMod ? `\x1b[6;${m}~` : '\x1b[6~';
  }
}
