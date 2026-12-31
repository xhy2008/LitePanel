import { describe, expect, it } from 'vitest';
import {
  applyKeyModifiers,
  ctrlChar,
  encodeSpecialKey,
  modifierParam,
  NO_MODS,
} from '../composables/terminalKeys';

describe('终端小键盘：特殊键序列', () => {
  it('Esc / Tab / 字面 / 和 -', () => {
    expect(encodeSpecialKey('esc')).toBe('\x1b');
    expect(encodeSpecialKey('tab')).toBe('\t');
    expect(encodeSpecialKey('slash')).toBe('/');
    expect(encodeSpecialKey('dash')).toBe('-');
    expect(encodeSpecialKey('ctrl')).toBe('');
    expect(encodeSpecialKey('alt')).toBe('');
  });

  it('方向键 / Home / End 普通模式用 CSI', () => {
    expect(encodeSpecialKey('left')).toBe('\x1b[D');
    expect(encodeSpecialKey('up')).toBe('\x1b[A');
    expect(encodeSpecialKey('down')).toBe('\x1b[B');
    expect(encodeSpecialKey('right')).toBe('\x1b[C');
    expect(encodeSpecialKey('home')).toBe('\x1b[H');
    expect(encodeSpecialKey('end')).toBe('\x1b[F');
  });

  it('application cursor keys (DECCKM) 用 SS3', () => {
    const opts = { applicationCursorKeys: true };
    expect(encodeSpecialKey('up', NO_MODS, opts)).toBe('\x1bOA');
    expect(encodeSpecialKey('left', NO_MODS, opts)).toBe('\x1bOD');
    expect(encodeSpecialKey('home', NO_MODS, opts)).toBe('\x1bOH');
    expect(encodeSpecialKey('end', NO_MODS, opts)).toBe('\x1bOF');
  });

  it('带 Ctrl/Alt 的方向键与 Home/End 用 CSI 修饰参数', () => {
    expect(encodeSpecialKey('up', { ctrl: true, alt: false })).toBe('\x1b[1;5A');
    expect(encodeSpecialKey('up', { ctrl: false, alt: true })).toBe('\x1b[1;3A');
    expect(encodeSpecialKey('up', { ctrl: true, alt: true })).toBe('\x1b[1;7A');
    expect(encodeSpecialKey('home', { ctrl: true, alt: false })).toBe('\x1b[1;5H');
    expect(encodeSpecialKey('end', { ctrl: false, alt: true })).toBe('\x1b[1;3F');
    // DECCKM 也不影响带修饰的 CSI 形式
    expect(
      encodeSpecialKey('up', { ctrl: true, alt: false }, { applicationCursorKeys: true }),
    ).toBe('\x1b[1;5A');
  });

  it('PgUp/PgDn 与修饰组合', () => {
    expect(encodeSpecialKey('pgup')).toBe('\x1b[5~');
    expect(encodeSpecialKey('pgdn')).toBe('\x1b[6~');
    expect(encodeSpecialKey('pgup', { ctrl: true, alt: false })).toBe('\x1b[5;5~');
    expect(encodeSpecialKey('pgdn', { ctrl: false, alt: true })).toBe('\x1b[6;3~');
  });

  it('修饰参数与普通字符组合', () => {
    expect(modifierParam({ ctrl: false, alt: false })).toBe(1);
    expect(modifierParam({ ctrl: true, alt: false })).toBe(5);
    expect(modifierParam({ ctrl: false, alt: true })).toBe(3);
    expect(modifierParam({ ctrl: true, alt: true })).toBe(7);
    expect(applyKeyModifiers('c', { ctrl: true, alt: false })).toBe('\x03');
    expect(applyKeyModifiers('C', { ctrl: true, alt: false })).toBe('\x03');
    expect(applyKeyModifiers('x', { ctrl: false, alt: true })).toBe('\x1bx');
    expect(applyKeyModifiers('c', { ctrl: true, alt: true })).toBe('\x1b\x03');
    expect(encodeSpecialKey('slash', { ctrl: true, alt: false })).toBe('\x1f');
    expect(encodeSpecialKey('dash', { ctrl: true, alt: false })).toBe('\x1f');
    expect(encodeSpecialKey('tab', { ctrl: false, alt: true })).toBe('\x1b\t');
  });

  it('Ctrl 字符映射', () => {
    expect(ctrlChar('@')).toBe('\x00');
    expect(ctrlChar(' ')).toBe('\x00');
    expect(ctrlChar('a')).toBe('\x01');
    expect(ctrlChar('z')).toBe('\x1a');
    expect(ctrlChar('[')).toBe('\x1b');
    expect(ctrlChar('?')).toBe('\x7f');
    expect(ctrlChar('/')).toBe('\x1f');
  });
});
