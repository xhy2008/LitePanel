import type { PowerStat, Snapshot } from '../api/metrics';

export interface TickBar {
  name: string;
  value?: number;
  color?: string;
  /** 该格是一根分隔线（见 MetricTicks）—— 不是指标，不该有值。 */
  sep?: boolean;
}

// 手机顶栏竖条的映射：4 指标（CPU/内存/功耗/显存）+ 分隔 + **每一块盘**。
// 规格取自 UI原型-手机版-v2 的 .vbs。
//
// 右栏外壳与登录页共用这一份：两处各写一遍必然漂移（功耗的 available/max
// 组合、盘的告警色阈值尤其容易只改一边）。
//
// 盘按占用率从高到低排：手机顶栏一行放不下时，被挤到边上的应该是"还空着
// 的那块"，而不是快满的那块。
/**
 * 功耗竖条按"满环参考"折成百分比：RAPL 封装上限 + 显卡功率上限。
 * 没有参考值时返回 undefined（竖条画 --），绝不用一个编出来的上限。
 */
function powerPct(p: PowerStat | null): number | undefined {
  if (!p?.available || p.watts == null || !p.max_watts) return undefined;
  return (p.watts / p.max_watts) * 100;
}

export function tickBars(s: Snapshot | null): TickBar[] {
  const bars: TickBar[] = [
    { name: 'CPU', value: s?.cpu?.percent ?? undefined, color: '#FF6600' },
    { name: '内存', value: s?.mem?.percent ?? undefined, color: '#3ba7ff' },
    { name: '功耗', value: powerPct(s?.power ?? null), color: '#2ecc71' },
    { name: '显存', value: s?.gpu?.available ? s.gpu.vram_percent ?? undefined : undefined, color: '#f5a623' },
    // 分隔线。用数据标记而不是"模板里第 4 格"：索引与数据两处各记一份，
    // 就会渲染出一格叫 "sep"、值 0% 的假指标（手机端真出现过）。
    { name: 'sep', sep: true },
  ];

  const disks = [...(s?.disks ?? [])].sort((a, b) => b.percent - a.percent);
  if (disks.length === 0) {
    // 还没收到快照：留一格占位，别让顶栏的右侧空出一块（看着像"盘掉了"）。
    bars.push({ name: '--' });
    return bars;
  }
  for (const d of disks) {
    bars.push({
      name: d.mountpoint,
      value: d.percent,
      color: d.percent > 90 ? 'var(--err)' : '#f5a623',
    });
  }
  return bars;
}
