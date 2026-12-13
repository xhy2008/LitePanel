// 与后端 internal/metrics/snapshot.go 的 JSON tag 一一对应。
// 后端字段用 snake_case（Go struct tag），这里保持同名 —— 前端不做
// camelCase 转换的原因：HTTP 与 WS 两条路序列化的是同一个 Go 类型，
// 一旦前端自己改名就会与其中一条悄悄漂移。
export interface DiskUsage {
  mountpoint: string;
  device: string;
  fstype: string;
  total: number;
  used: number;
  free: number;
  percent: number;
}

export interface MemStat {
  total: number;
  available: number;
  used: number;
  percent: number;
  swap_total: number;
  swap_used: number;
  swap_percent: number;
}

export interface CpuStat {
  percent: number | null;
  // 处理器温度（°C，hwmon coretemp/k10temp）。取不到时后端省略该字段。
  temp_c?: number | null;
  // 逐核占用百分比数组，采集器首次差分未建立时省略。
  cores?: number[];
  load1: number;
  load5: number;
  load15: number;
  cores_total: number;
}

// 显卡采样：显存占用 + 显卡温度 + 板卡功率，同一次 NVML 查询。
// 这里没有"GPU 利用率"——面板按需求展示整机功耗，而 NVML 的
// utilization.gpu 是"有 kernel 在跑的时间占比"，拿来当忙闲读会误导。
// Available=false 时带 reason 供仪表写诊断（设计 5.4 的降级路径）。
export interface GpuStat {
  available: boolean;
  name?: string;
  used?: number;
  total?: number;
  vram_percent: number | null;
  temp_c?: number | null;
  power_w?: number | null;
  power_limit_w?: number | null;
  reason?: string;
}

// 整机功耗：不是插座读数。RAPL 只覆盖处理器封装，显卡来自 NVML，
// 磁盘/风扇/VRM 损耗与电源效率都不在里面 —— cpu_watts/gpu_watts 就是
// 让副读数能把"这 106W 由什么组成"写清楚。
export interface PowerStat {
  available: boolean;
  watts: number | null;
  max_watts?: number | null;
  cpu_watts?: number | null;
  gpu_watts?: number | null;
  reason?: string;
}

export interface Snapshot {
  seq: number;
  ts: number;
  warming: boolean;
  cpu: CpuStat | null;
  mem: MemStat | null;
  disks: DiskUsage[];
  gpu: GpuStat | null;
  power: PowerStat | null;
}