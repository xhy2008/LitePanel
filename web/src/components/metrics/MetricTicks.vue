<script lang="ts">
export interface TickBar {
  name: string;
  value?: number; // 0..100，undefined = 无数据
  color?: string;
  /** 该格是一根分隔线，不是指标（无值、无名字、无轨道）。 */
  sep?: boolean;
}
</script>

<script setup lang="ts">
import { computed } from 'vue';
// 顶部竖条：CPU / 内存 / GPU / 显存 /（分隔线）/ 每块盘各一根。
// 对齐 UI原型-手机版-v2 的 .vbs：值 + 按比例填充的轨道 + 名称。
//
// 分隔线由**数据**（bars[i].sep）说明，不靠模板里硬编码的索引：两处各写
// 一份的后果是手机顶栏多出一格叫 "sep"、值 0% 的指标 —— 看起来像"有个
// 叫 sep 的盘占 0%"，而真正的分隔线就画在它左边。
const props = withDefaults(defineProps<{ bars?: TickBar[] }>(), { bars: () => [] });

// 没收到 bars 时的占位（名称固定，值走 '--'）。盘那一格只留一根 hdd：
// 真有一块盘时由 tickBars 按实际块数给，格数不写死在这里。
const DEFAULT_SLOTS: TickBar[] = [
  { name: 'CPU' },
  { name: '内存' },
  { name: 'GPU' },
  { name: '显存' },
  { name: 'sep', sep: true },
  { name: 'hdd' },
];

function pct(v: number | undefined): number {
  if (v === undefined || Number.isNaN(v)) return 0;
  return Math.max(0, Math.min(100, Math.round(v)));
}

function colorOf(b: TickBar): string {
  if (b.color) return b.color;
  const v = pct(b.value);
  if (v >= 85) return 'var(--err)';
  if (v >= 60) return 'var(--warn)';
  return 'var(--ok)';
}

// 格数由数据决定（盘有几块就是几根），不再拿一个固定长度去截。
const slots = computed<TickBar[]>(() => (props.bars.length > 0 ? props.bars : DEFAULT_SLOTS));
</script>

<template>
  <div class="vbs" role="img" aria-label="指标概览">
    <template v-for="(b, i) in slots" :key="i">
      <span v-if="b.sep" class="vb-sep" />
      <div v-else class="tick">
        <div class="tick-v">{{ b.value === undefined ? '--' : pct(b.value) + '%' }}</div>
        <div class="tick-track">
          <div class="tick-fill" :style="{ height: pct(b.value) + '%', background: colorOf(b) }" />
        </div>
        <div class="tick-n">{{ b.name }}</div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.vbs { display: flex; align-items: flex-end; gap: 6px; }
.vb-sep { width: 1px; height: 20px; background: var(--border); margin: 0 2px; }
/* flex: 0 1 26px —— 盘多到挤不下时让宽度收一点，而不是把后面的盘
   （占用率更低、被排序挤到右边的那几块）直接挤出屏幕。 */
.tick { display: flex; flex-direction: column; align-items: center; gap: 2px; width: 26px; flex: 0 1 26px; min-width: 14px; }
.tick-v { font-size: 9px; color: var(--text-dim); line-height: 1; }
.tick-track {
  width: 6px; height: 22px; border-radius: 3px; background: var(--border);
  display: flex; align-items: flex-end; overflow: hidden;
}
.tick-fill { width: 100%; border-radius: 3px; transition: height 0.4s ease; }
.tick-n {
  font-size: 9px; color: var(--text-dim); line-height: 1; max-width: 26px;
  overflow: hidden; white-space: nowrap;
}
</style>
