<script setup lang="ts">
import type { SpecialKey } from '../../composables/terminalKeys';

// 手机终端顶部的快捷键小键盘。按钮用 pointerdown 直接触发并 preventDefault：
// 普通 click 会先让按钮抢走焦点，隐藏 textarea 失焦后软键盘立刻收起，
// 用户点一下 Ctrl 键盘就没了；阻止默认焦点移动才能保持输入法常驻。
// Ctrl/Alt 是 sticky 修饰键：点亮后下一次按键（包括软键盘输入）会带修饰，
// 随后自动复位。
const props = defineProps<{ ctrl: boolean; alt: boolean; flush?: boolean }>();
const emit = defineEmits<{
  key: [key: SpecialKey];
  toggle: [mod: 'ctrl' | 'alt'];
  dismiss: [];
}>();

interface KeyDef {
  key: SpecialKey;
  label: string;
  aria?: string;
}

const row1: KeyDef[] = [
  { key: 'esc', label: 'Esc' },
  { key: 'tab', label: 'Tab' },
  { key: 'ctrl', label: 'Ctrl' },
  { key: 'alt', label: 'Alt' },
  { key: 'slash', label: '/' },
  { key: 'dash', label: '-' },
];

const row2: KeyDef[] = [
  { key: 'home', label: 'Home' },
  { key: 'end', label: 'End' },
  { key: 'pgup', label: 'PgUp' },
  { key: 'pgdn', label: 'PgDn' },
  { key: 'left', label: '◀', aria: '左方向键' },
  { key: 'up', label: '▲', aria: '上方向键' },
  { key: 'down', label: '▼', aria: '下方向键' },
  { key: 'right', label: '▶', aria: '右方向键' },
];

function activeMod(d: KeyDef): boolean {
  return (d.key === 'ctrl' && props.ctrl) || (d.key === 'alt' && props.alt);
}

function fire(e: Event, fn: () => void) {
  // 只响应主键（触摸是 button=0），右键/中键不该往终端里塞字符。
  if ('button' in e && (e as MouseEvent).button !== 0) return;
  e.preventDefault();
  e.stopPropagation();
  fn();
}

function press(e: Event, d: KeyDef) {
  fire(e, () => {
    if (d.key === 'ctrl' || d.key === 'alt') emit('toggle', d.key);
    else emit('key', d.key);
  });
}
</script>

<template>
  <div class="keybar" :class="{ flush: props.flush }" role="toolbar" aria-label="终端快捷键">
    <div class="kr">
      <button
        v-for="d in row1"
        :key="d.key"
        type="button"
        tabindex="-1"
        class="kbk"
        :class="{ on: activeMod(d), mod: d.key === 'ctrl' || d.key === 'alt' }"
        :data-key="d.key"
        :aria-label="d.aria || d.label"
        :aria-pressed="d.key === 'ctrl' || d.key === 'alt' ? activeMod(d) : undefined"
        @pointerdown="press($event, d)"
      >
        {{ d.label }}
      </button>
      <button
        type="button"
        tabindex="-1"
        class="kbk dim"
        data-key="dismiss"
        aria-label="收起键盘"
        @pointerdown="fire($event, () => emit('dismiss'))"
      >
        ⌄
      </button>
    </div>
    <div class="kr">
      <button
        v-for="d in row2"
        :key="d.key"
        type="button"
        tabindex="-1"
        class="kbk"
        :data-key="d.key"
        :aria-label="d.aria || d.label"
        @pointerdown="press($event, d)"
      >
        {{ d.label }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.keybar {
  display: flex;
  flex-direction: column;
  gap: 4px;
  flex-shrink: 0;
  padding: 4px 4px calc(4px + env(safe-area-inset-bottom, 0px));
  background: var(--bg-elev);
  border-top: 1px solid var(--border);
  user-select: none;
  -webkit-user-select: none;
  touch-action: manipulation;
}
.keybar.flush {
  /* 软键盘弹出时紧贴输入法上沿：去掉安全区与底边留白，避免中间空一大条
     压缩终端可见行数（iOS 的 safe-area inset 在键盘弹出时仍可能非零）。 */
  padding-bottom: 1px;
}
.kr {
  display: flex;
  gap: 4px;
}
.kbk {
  flex: 1 1 0;
  min-width: 0;
  height: 36px;
  padding: 0 2px;
  display: grid;
  place-items: center;
  font: 12px/1 ui-monospace, SFMono-Regular, Menlo, monospace;
  color: var(--text-dim);
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: 6px;
  cursor: pointer;
  user-select: none;
  -webkit-user-select: none;
  -webkit-tap-highlight-color: transparent;
  touch-action: manipulation;
}
.kbk.mod {
  font-weight: 600;
}
.kbk:active {
  background: var(--card-2);
  color: var(--text);
}
.kbk.on {
  background: var(--accent);
  border-color: var(--accent);
  color: #fff;
}
.kbk.dim {
  color: var(--text-mute);
  font-size: 15px;
}
</style>
