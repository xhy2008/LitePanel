import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import MetricsPanel from '../components/metrics/MetricsPanel.vue';
import type { Snapshot } from '../api/metrics';

// 右栏/手机顶栏共用的实时仪表面板。
//
// 为什么要抽出来：PC 右栏和手机顶栏要显示同一套指标，两处各写一遍
// 「4 个 Gauge 的 value/sub/unavailable 映射」必然漂移（GPU 的
// unavailable/reason 组合尤其绕）。规格取自 UI原型-电脑版-v3 的
// .ggrid/.gcell，不另发明布局。

const CIR = 2 * Math.PI * 33;
function dash(pct: number): string {
  return `${((CIR * pct) / 100).toFixed(1)} ${CIR.toFixed(1)}`;
}

function snap(over: Partial<Snapshot> = {}): Snapshot {
  return {
    seq: 1, ts: 1, warming: false,
    cpu: { percent: 42, cores_total: 16, load1: 1.5, load5: 1.2, load15: 1.0 },
    mem: {
      total: 8e9, available: 3e9, used: 5e9, percent: 62.5,
      swap_total: 0, swap_used: 0, swap_percent: 0,
    },
    disks: [
      { mountpoint: '/', device: '/dev/sda1', fstype: 'ext4', total: 1e11, used: 5e10, free: 5e10, percent: 50 },
    ],
    gpu: null, power: null,
    ...over,
  };
}

describe('MetricsPanel', () => {
  // 仪表盘按需求换成：CPU（带温度）、内存、功耗（整机）、显存（带显卡温度）。
  // GPU 利用率不再出现在任何一格里。
  it('渲染 4 个环形仪表（CPU/内存/功耗/显存）+ 磁盘区', () => {
    const w = mount(MetricsPanel, { props: { snapshot: snap() } });
    const names = w.findAll('.g-n').map((n) => n.text());
    expect(names).toEqual(['CPU', '内存', '功耗', '显存']);
    expect(w.text()).toContain('磁盘');
    expect(w.text()).not.toContain('GPU 利用率');
  });

  it('温度挂在 CPU 与显存下方', () => {
    const w = mount(MetricsPanel, {
      props: {
        snapshot: snap({
          cpu: { percent: 42, cores_total: 16, load1: 1.5, load5: 1, load15: 1, temp_c: 58 },
          gpu: {
            available: true, used: 2e9, total: 8e9, vram_percent: 25, temp_c: 57,
          },
        }),
      },
    });
    const subs = w.findAll('.g-x').map((x) => x.text());
    expect(subs[0]).toContain('58°C');
    expect(subs[0]).toContain('负载 1.50');
    // 功耗这一格在本用例里不可用 → 没有副读数，所以显存是第 3 个 .g-x
    expect(subs[2]).toContain('57°C');
    expect(subs[2]).toContain('2.0 / 8.0G');
  });

  it('CPU 温度取不到时只写负载（不画 0°C）', () => {
    const w = mount(MetricsPanel, { props: { snapshot: snap() } });
    expect(w.findAll('.g-x')[0].text()).toBe('负载 1.50');
  });

  // 功耗不是百分比：中心写 "106W"，环按 功率/满环参考 填充。
  it('功耗仪表中心写瓦数，副读数拆出 CPU/GPU', () => {
    const w = mount(MetricsPanel, {
      props: {
        snapshot: snap({
          power: { available: true, watts: 106.4, max_watts: 275, cpu_watts: 41, gpu_watts: 65 },
        }),
      },
    });
    const cells = w.findAll('.gcell');
    expect(cells[2].find('.g-v').text()).toBe('106W');
    expect(cells[2].find('.g-x').text()).toBe('CPU 41W · GPU 65W');
    expect(cells[2].find('.g-fg').attributes('stroke-dasharray')).toBe(dash(39));
  });

  it('没有满环参考时环画空，但瓦数照写', () => {
    const w = mount(MetricsPanel, {
      props: { snapshot: snap({ power: { available: true, watts: 106, max_watts: null } }) },
    });
    const cell = w.findAll('.gcell')[2];
    expect(cell.find('.g-v').text()).toBe('106W');
    expect(cell.find('.g-fg').attributes('stroke-dasharray')).toBe(dash(0));
  });

  it('功耗不可用时灰显并给出原因', () => {
    const w = mount(MetricsPanel, {
      props: { snapshot: snap({ power: { available: false, watts: null, reason: '没有 RAPL 功耗域' } }) },
    });
    expect(w.text()).toContain('没有 RAPL 功耗域');
    expect(w.findAll('.gcell')[2].find('.g-v').text()).toBe('--');
  });

  it('数值与 dasharray 按快照绘制', () => {
    const w = mount(MetricsPanel, { props: { snapshot: snap() } });
    const fg = w.findAll('.g-fg');
    expect(fg[0].attributes('stroke-dasharray')).toBe(dash(42));
    expect(fg[1].attributes('stroke-dasharray')).toBe(dash(63)); // 62.5 → 四舍五入
  });

  it('中心读数 + 环外次要读数（CPU 负载、内存用量）', () => {
    const w = mount(MetricsPanel, { props: { snapshot: snap() } });
    const subs = w.findAll('.g-x').map((s) => s.text());
    expect(subs[0]).toContain('1.50');   // load1
    expect(subs[1]).toContain('5.0');
    expect(subs[1]).toContain('8.0');
  });

  it('快照为 null 时全部画空环，绝不显示 0%', () => {
    const w = mount(MetricsPanel, { props: { snapshot: null } });
    for (const el of w.findAll('.g-v')) expect(el.text()).toBe('--');
  });

  it('显卡不可用时显存格灰显并给出原因', () => {
    const w = mount(MetricsPanel, {
      props: { snapshot: snap({ gpu: { available: false, vram_percent: null, reason: '未检测到 GPU 驱动' } }) },
    });
    expect(w.text()).toContain('未检测到 GPU 驱动');
  });

  it('磁盘交给 DiskBars 渲染', () => {
    const w = mount(MetricsPanel, { props: { snapshot: snap() } });
    expect(w.find('.disk-item').exists()).toBe(true);
  });
});