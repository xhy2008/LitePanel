import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import TouchKeybar from '../components/terminal/TouchKeybar.vue';

describe('终端小键盘', () => {
  it('包含要求的全部按键，两行布局带 aria 与 tabindex=-1', () => {
    const w = mount(TouchKeybar, { props: { ctrl: false, alt: false } });
    const keys = ['esc', 'tab', 'ctrl', 'alt', 'home', 'end', 'pgup', 'pgdn', 'left', 'up', 'down', 'right', 'slash', 'dash'];
    for (const k of keys) {
      const b = w.find(`[data-key="${k}"]`);
      expect(b.exists(), k).toBe(true);
      expect(b.attributes('tabindex')).toBe('-1');
      expect(b.attributes('aria-label')).toBeTruthy();
    }
    // 两行：第一行 6 个要求键 + 收起键盘，第二行 8 个
    const rows = w.findAll('.kr');
    expect(rows).toHaveLength(2);
    expect(rows[0].findAll('.kbk')).toHaveLength(7);
    expect(rows[1].findAll('.kbk')).toHaveLength(8);
  });

  it('pointerdown 直接发键并阻止默认行为（不抢焦点）', async () => {
    const w = mount(TouchKeybar, { props: { ctrl: false, alt: false }, attachTo: document.body });
    const btn = w.find('[data-key="esc"]');
    const ev = new Event('pointerdown', { bubbles: true, cancelable: true });
    btn.element.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(true);
    expect(w.emitted('key')).toEqual([['esc']]);

    const slash = w.find('[data-key="slash"]');
    await slash.trigger('pointerdown');
    expect(w.emitted('key')).toEqual([['esc'], ['slash']]);
    w.unmount();
  });

  it('Ctrl/Alt 是 sticky 状态开关，激活时高亮', async () => {
    const w = mount(TouchKeybar, { props: { ctrl: true, alt: false } });
    expect(w.find('[data-key="ctrl"]').classes()).toContain('on');
    expect(w.find('[data-key="ctrl"]').attributes('aria-pressed')).toBe('true');
    expect(w.find('[data-key="alt"]').attributes('aria-pressed')).toBe('false');
    await w.find('[data-key="ctrl"]').trigger('pointerdown');
    await w.find('[data-key="alt"]').trigger('pointerdown');
    expect(w.emitted('toggle')).toEqual([['ctrl'], ['alt']]);
  });

  it('flush 模式去掉底部安全区留白，紧贴输入法上沿', () => {
    const w = mount(TouchKeybar, { props: { ctrl: false, alt: false, flush: true } });
    expect(w.find('.keybar').classes()).toContain('flush');
  });

  it('收起键盘按钮发 dismiss', async () => {
    const w = mount(TouchKeybar, { props: { ctrl: false, alt: false } });
    await w.find('[data-key="dismiss"]').trigger('pointerdown');
    expect(w.emitted('dismiss')).toHaveLength(1);
  });
});
