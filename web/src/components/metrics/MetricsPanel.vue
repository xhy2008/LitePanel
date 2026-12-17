<script lang="ts">
export default { name: 'MetricsPanel' };
</script>

<script setup lang="ts">
import { computed } from 'vue';
import Gauge from './Gauge.vue';
import DiskBars from './DiskBars.vue';
import type { Snapshot } from '../../api/metrics';

// 实时仪表面板：4 个环形仪表 + 磁盘条。
// 规格取自 UI原型-电脑版-v3 的 .ggrid/.gcell（128px 窄栏里纵向堆叠），
// 右栏与手机顶栏共用同一份数据源 —— 两处各写一遍 unavailable/reason 组合必然漂移。
//
// 四个环：CPU（下方带温度）、内存、功耗（整机）、显存（下方带显卡温度）。
// GPU 利用率不在展示之列，理由见 api/metrics.ts 里 GpuStat 的注释。
const props = defineProps<{ snapshot: Snapshot | null }>();

const s = computed(() => props.snapshot);

const gpu = computed(() => s.value?.gpu ?? null);
const power = computed(() => s.value?.power ?? null);

// 显存与显卡温度共用一次 NVML 探测结果：不可用时原因相同。
const gpuReason = computed(() => gpu.value?.reason || '');

function num(v: number | null | undefined): number | undefined {
  return v === null || v === undefined ? undefined : v;
}

// 功耗环的填充比例：功率 ÷ 满环参考（RAPL 封装上限 + 显卡功率上限）。
// 没有参考值时不给 value（环画空），中心仍然写 "106W" —— 有数就显示数，
// 只是环没法按比例画；编一个假上限比空环更糟。
const powerPct = computed(() => {
  const p = power.value;
  if (!p?.available || p.watts == null || !p.max_watts) return undefined;
  return (p.watts / p.max_watts) * 100;
});

const powerText = computed(() => {
  const p = power.value;
  return p?.available && p.watts != null ? `${Math.round(p.watts)}W` : '';
});

// 环外次要读数：只放「一眼想知道的第二件事」，各一行。
// 温度排在最前 —— 它是最容易出问题、也最需要立刻看见的那一项。
const cpuSub = computed(() => {
  const c = s.value?.cpu;
  if (!c) return '';
  const parts: string[] = [];
  if (c.temp_c != null) parts.push(`${Math.round(c.temp_c)}°C`);
  parts.push(`负载 ${c.load1.toFixed(2)}`);
  return parts.join(' · ');
});
const memSub = computed(() => {
  const m = s.value?.mem;
  return m ? `${(m.used / 1e9).toFixed(1)} / ${(m.total / 1e9).toFixed(1)}G` : '';
});

// 功耗副读数把两部分分别写出来：合计数容易被当成插座读数，而它其实
// 只有处理器封装（RAPL）与显卡板卡（NVML），盘和风扇不在里面。
const powerSub = computed(() => {
  const p = power.value;
  if (!p?.available) return '';
  const parts: string[] = [];
  if (p.cpu_watts != null) parts.push(`CPU ${Math.round(p.cpu_watts)}W`);
  if (p.gpu_watts != null) parts.push(`GPU ${Math.round(p.gpu_watts)}W`);
  return parts.join(' · ');
});

// 显存：用量 + 显卡温度（温度写在显存下方）。
const vramSub = computed(() => {
  const v = gpu.value;
  if (!v?.available || v.total == null) return '';
  const parts = [`${((v.used ?? 0) / 1e9).toFixed(1)} / ${(v.total / 1e9).toFixed(1)}G`];
  if (v.temp_c != null) parts.push(`${Math.round(v.temp_c)}°C`);
  return parts.join(' · ');
});
</script>

<template>
  <div class="metrics-panel">
    <div class="ggrid">
      <div class="gcell">
        <Gauge name="CPU" :value="num(s?.cpu?.percent)" :sub="cpuSub" color="#FF6600" />
      </div>
      <div class="gcell">
        <Gauge name="内存" :value="num(s?.mem?.percent)" :sub="memSub" color="#3ba7ff" />
      </div>
      <div class="gcell">
        <Gauge
          name="功耗"
          :value="powerPct"
          :text="powerText"
          :unavailable="!power?.available"
          :reason="power?.reason || ''"
          :sub="powerSub"
          color="#2ecc71"
        />
      </div>
      <div class="gcell">
        <Gauge
          name="显存"
          :value="num(gpu?.available ? gpu?.vram_percent : null)"
          :unavailable="!gpu?.available"
          :reason="gpuReason"
          :sub="vramSub"
          color="#f5a623"
        />
      </div>
    </div>
    <div class="rail-h disk-head"><span>磁盘</span></div>
    <DiskBars :disks="s?.disks ?? []" />
  </div>
</template>

<style scoped>
/* 原型 .ggrid：纵向堆叠，间距 7px */
.ggrid {
  display: flex;
  flex-direction: column;
  gap: 7px;
}
/* 原型 .gcell：卡片底 + 居中 */
.gcell {
  background: var(--card);
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-md);
  padding: 9px 4px 7px;
  display: flex;
  flex-direction: column;
  align-items: center;
}
.disk-head {
  margin: 8px 0 6px;
}
.rail-h {
  font-size: 9px;
  color: var(--text-mute);
  letter-spacing: 1px;
  text-transform: uppercase;
}
</style>
