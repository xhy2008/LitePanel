import { describe, expect, it } from 'vitest';
import { tickBars } from '../composables/metricsTicks';
import type { Snapshot } from '../api/metrics';

// 手机顶栏竖条的映射（4 指标 + 分隔 + 每块盘），右栏外壳与手机顶栏共用一份。
// 两处各写一遍必然漂移（原型手机版 v2：CPU/内存/GPU/显存 + 分隔 + 占用最高的盘）。

function snap(over: Partial<Snapshot> = {}): Snapshot {
  return {
    seq: 1, ts: 1, warming: false,
    cpu: { percent: 10, cores_total: 4, load1: 0, load5: 0, load15: 0 },
    mem: { total: 1, available: 1, used: 0, percent: 20, swap_total: 0, swap_used: 0, swap_percent: 0 },
    disks: [
      { mountpoint: '/', device: 'a', fstype: 'ext4', total: 1, used: 0.4, free: 0.6, percent: 40 },
      { mountpoint: '/data', device: 'b', fstype: 'ext4', total: 1, used: 0.9, free: 0.1, percent: 90 },
    ],
    gpu: null, power: null,
    ...over,
  };
}

describe('tickBars', () => {
  // 盘有几块就几根：手机上"只显示一块"曾经让人以为另一块盘不见了。
  it('4 指标 + 分隔 + 每块盘各一格', () => {
    const bars = tickBars(snap());
    // 按占用率从高到低：/data 90% 在 / 40% 前面
    expect(bars.map((b) => b.name)).toEqual(['CPU', '内存', '功耗', '显存', 'sep', '/data', '/']);
    expect(bars[5].value).toBe(90);
    expect(bars[6].value).toBe(40);
  });

  it('只有一块盘时就是 6 格（不留空位）', () => {
    const one = snap();
    one.disks = [one.disks[0]];
    const bars = tickBars(one);
    expect(bars).toHaveLength(6);
    expect(bars[5].name).toBe('/');
  });

  it('四块盘也不截断', () => {
    const many = snap();
    many.disks = ['/a', '/b', '/c', '/d'].map((m, i) => ({
      mountpoint: m, device: 'd', fstype: 'ext4', total: 1, used: 0.1, free: 0.9, percent: 10 * (i + 1),
    }));
    const bars = tickBars(many);
    expect(bars).toHaveLength(9);
    expect(bars.slice(5).map((b) => b.name)).toEqual(['/d', '/c', '/b', '/a']);
  });

  // 分隔线必须是**数据**标记（sep: true），而不是"模板里第 4 格"：
  // 两处各记一份就会渲染出一根叫 sep、值 0% 的假指标（手机端真出现过）。
  it('第 5 格是分隔线，且没有值', () => {
    const bars = tickBars(snap());
    expect(bars[4].sep).toBe(true);
    expect(bars[4].value).toBeUndefined();
    for (const i of [0, 1, 2, 3, 5]) expect(bars[i].sep).toBeUndefined();
  });

  it('占用率最高的那块排在最前', () => {
    expect(tickBars(snap())[5].name).toBe('/data');
  });

  it('占用 >90% 的盘用告警色', () => {
    const hot = snap();
    hot.disks[1].percent = 95;
    expect(tickBars(hot)[5].color).toBe('var(--err)');
  });

  it('无快照时全格无值（画 --），名称仍在', () => {
    const bars = tickBars(null);
    expect(bars).toHaveLength(6);
    for (const b of bars.slice(0, 4)) expect(b.value).toBeUndefined();
    expect(bars[5].name).toBe('--');
  });

  it('盘还没到时也留一格占位，不空出右边一半', () => {
    const bars = tickBars({ ...snap(), disks: [] });
    expect(bars).toHaveLength(6);
    expect(bars[5].name).toBe('--');
    expect(bars[5].value).toBeUndefined();
  });

  it('功耗不可用时该格无值而不是 0', () => {
    const s = snap({ power: { available: false, watts: null, reason: 'no rapl' } });
    expect(tickBars(s)[2].value).toBeUndefined();
  });

  // 功耗不是百分比：竖条按"满环参考"折算（RAPL 封装上限 + 显卡上限），
  // 但**读数写瓦**—— 同一个数在手机和电脑上不能有两种单位。
  it('功耗竖条 = 功率 ÷ 满环参考，读数写瓦', () => {
    const s = snap({
      power: { available: true, watts: 110, max_watts: 275, cpu_watts: 45, gpu_watts: 65 },
    });
    expect(tickBars(s)[2].name).toBe('功耗');
    expect(tickBars(s)[2].value).toBeCloseTo(40, 5);
    expect(tickBars(s)[2].text).toBe('110W');
  });

  it('温度挂在 CPU 与显存下面（取不到就不写）', () => {
    const s = snap({
      cpu: { percent: 10, cores_total: 16, load1: 1, load5: 1, load15: 1, temp_c: 55.4 },
      gpu: { available: true, vram_percent: 11, used: 1e9, total: 8e9, temp_c: 57 },
    });
    const bars = tickBars(s);
    expect(bars[0].sub).toBe('55°C');
    expect(bars[3].sub).toBe('57°C');

    const cold = tickBars(snap());
    expect(cold[0].sub).toBeUndefined();
    expect(cold[3].sub).toBeUndefined();
  });

  it('没有满环参考时竖条不填充，但瓦数照写（有数就显示数）', () => {
    const s = snap({ power: { available: true, watts: 110, max_watts: null } });
    expect(tickBars(s)[2].value).toBeUndefined();
    expect(tickBars(s)[2].text).toBe('110W');
  });

  it('显存取显卡采样的 vram_percent', () => {
    const s = snap({
      gpu: { available: true, vram_percent: 77, used: 8e9, total: 11e9, temp_c: 57 },
    });
    expect(tickBars(s)[3].value).toBe(77);
  });

  it('显卡不可用时显存格无值而不是 0', () => {
    const s = snap({ gpu: { available: false, vram_percent: null, reason: 'no nvml' } });
    expect(tickBars(s)[3].value).toBeUndefined();
  });
});