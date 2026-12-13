<script lang="ts">
export default { name: 'Gauge' };
</script>

<script setup lang="ts">
import { computed } from 'vue';

const props = withDefaults(
  defineProps<{
    name: string;
    value?: number | null;
    // text 覆盖中心读数：功耗这类"不是百分比"的量需要显示 "106W"，
    // 而环的填充仍然按 value（0..100）画。
    text?: string;
    sub?: string;
    unavailable?: boolean;
    reason?: string;
    color?: string;
  }>(),
  { value: undefined, text: '', sub: '', unavailable: false, reason: '', color: '#FF6600' },
);

// r=33，环径 72px，描边 6px（v3 原型）
const CIR = 2 * Math.PI * 33; // ≈207.345

const safePct = computed(() => {
  if (props.value === undefined || props.value === null) return null;
  return Math.max(0, Math.min(100, Math.round(props.value)));
});

const dashArray = computed(() => {
  const p = safePct.value;
  // 没有数值时**不画**填充。曾经这里写的是 CIR CIR —— 那等于把整圈描满，
  // 未知值看起来就是 100%，比空环误导得多（功耗刚上线时满环配 -- 就是这么来的）。
  if (p === null) return `${(0).toFixed(1)} ${CIR.toFixed(1)}`;
  const fill = (CIR * p) / 100;
  return `${fill.toFixed(1)} ${CIR.toFixed(1)}`;
});

const displayValue = computed(() => {
  if (props.unavailable) return '--';
  // text 优先于百分比；但"有数、只是环没法按比例画"（没有满环参考）时
  // 也必须把 text 写出来 —— 否则用户看到的是一格 -- 配一根空环，
  // 明明功率是读到了的。
  if (props.text) return props.text;
  if (safePct.value === null) return '--';
  return String(safePct.value);
});
</script>

<template>
  <div class="g" :class="{ unavailable }">
    <svg width="72" height="72" viewBox="0 0 72 72">
      <circle class="g-bg" cx="36" cy="36" r="33" />
      <circle
        class="g-fg"
        cx="36"
        cy="36"
        r="33"
        :stroke="unavailable ? 'var(--border)' : color"
        :stroke-dasharray="dashArray"
        transform="rotate(-90 36 36)"
      />
    </svg>
    <div class="g-c">
      <div class="g-v">
        {{ displayValue }}<small v-if="!text && !unavailable && safePct !== null">%</small>
      </div>
      <div class="g-n">{{ name }}</div>
      <div class="g-ua" v-if="unavailable">不可用</div>
      <div v-if="unavailable && reason" class="g-reason">{{ reason }}</div>
    </div>
    <div v-if="sub && !unavailable" class="g-x">{{ sub }}</div>
  </div>
</template>

<style scoped>
.g {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  width: 72px;
}
.g.unavailable {
  opacity: 0.5;
}
.g-bg {
  fill: none;
  stroke: var(--border);
  stroke-width: 6;
}
.g-fg {
  fill: none;
  stroke-width: 6;
  stroke-linecap: round;
  transition: stroke-dasharray 0.8s cubic-bezier(0.4, 0, 0.2, 1);
}
.g-c {
  position: absolute;
  top: 0;
  left: 0;
  width: 72px;
  height: 72px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  pointer-events: none;
}
.g-v {
  font-size: 17px;
  font-weight: 700;
  color: var(--text);
  line-height: 1.2;
}
.g-v small {
  font-size: 10px;
  font-weight: 400;
}
.g-n {
  font-size: 10px;
  color: var(--text-dim);
  line-height: 1.3;
}
.g-reason {
  font-size: 7px;
  color: var(--text-dim);
  max-width: 68px;
  text-align: center;
  line-height: 1.2;
}
.g-x {
  font-size: 8.5px;
  color: var(--text-dim);
  line-height: 1.3;
  margin-top: 2px;
}
</style>