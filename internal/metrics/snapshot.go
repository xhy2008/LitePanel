package metrics

// ChannelMetrics 是指标频道名。hub 的订阅计数用它驱动采集器启停（D6）。
const ChannelMetrics = "metrics"

// Snapshot 是一次采集的完整快照，直接作为 WS data 帧的 d 与
// GET /api/metrics/snapshot 的响应体。字段命名走 snake_case 与
// 设计 15 节的帧格式一致。
//
// 指针字段表示"这一项本轮没取到"，前端渲染成 --；
// 不用 0 表示未知，因为 0 会被读成"完全空闲"。
type Snapshot struct {
	Seq     uint64 `json:"seq"`
	TS      int64  `json:"ts"` // Unix 秒
	Warming bool   `json:"warming"`

	CPU   *CPUStat   `json:"cpu"`
	Mem   *MemStat   `json:"mem"`
	Disks []DiskStat `json:"disks,omitempty"`

	// GPU 是显卡的显存/温度/功率（同一份 NVML 采样，拆开传没有意义）。
	GPU *GPUStat `json:"gpu"`
	// Power 是整机功耗。它不来自显卡，而是"能测到的部分"的合计：
	// CPU 封装（RAPL）+ 显卡（NVML），见 composePower。
	Power *PowerStat `json:"power"`
}

type CPUStat struct {
	Percent *float64 `json:"percent"` // 差分不可用时为 null
	// TempC 是处理器温度（摄氏度，hwmon coretemp/k10temp）。指针：读不到就是
	// 未知，前端不显示那一段而不是画 0°C。
	TempC      *float64  `json:"temp_c,omitempty"`
	Cores      []float64 `json:"cores,omitempty"`
	Load1      float64   `json:"load1"`
	Load5      float64   `json:"load5"`
	Load15     float64   `json:"load15"`
	CoresTotal int       `json:"cores_total"`
}

type MemStat struct {
	Total     uint64  `json:"total"`
	Available uint64  `json:"available"`
	Used      uint64  `json:"used"`
	Percent   float64 `json:"percent"`

	SwapTotal uint64  `json:"swap_total"`
	SwapUsed  uint64  `json:"swap_used"`
	SwapPct   float64 `json:"swap_percent"`
}

type DiskStat struct {
	Mountpoint string  `json:"mountpoint"`
	Device     string  `json:"device"`
	FSType     string  `json:"fstype"`
	Total      uint64  `json:"total"`
	Used       uint64  `json:"used"`
	Free       uint64  `json:"free"`
	Percent    float64 `json:"percent"`
}

// GPUStat 是显卡的一份采样。
//
// 这里**没有利用率**：面板展示的是显存占用、显卡温度和整机功耗（GPU 利用率
// 换成了功耗仪表的输入之一）。NVML 的 utilization.gpu 是"采样周期内有 kernel
// 在执行的时间占比"，拿来当"显卡忙不忙"读会误导人，而它对功耗与温度没有
// 任何贡献 —— 少一个字段就少一处误读。
type GPUStat struct {
	Available bool     `json:"available"`
	Name      string   `json:"name,omitempty"`
	Used      uint64   `json:"used,omitempty"`
	Total     uint64   `json:"total,omitempty"`
	VRAMPct   *float64 `json:"vram_percent"`
	TempC     *float64 `json:"temp_c,omitempty"`
	PowerW    *float64 `json:"power_w,omitempty"`
	// PowerLimit 是这张卡的功率上限，仪表满环的参考值之一（见 composePower）。
	PowerLimit *float64 `json:"power_limit_w,omitempty"`
	Reason     string   `json:"reason,omitempty"` // 不可用原因，人类可读
}

// PowerStat 是整机功耗。
//
// 语义要说清：这是**不是插座读数**。RAPL 只覆盖处理器封装，显卡是 NVML 的
// 板卡功率，两块磁盘、风扇、VRM 损耗、电源效率都不在里面。所以前端副读数
// 会把 CPU 与 GPU 两部分分别写出来，用户能一眼看出"这 157W 由什么组成"。
type PowerStat struct {
	Available bool     `json:"available"`
	Watts     *float64 `json:"watts"` // 可测部分合计
	MaxWatts  *float64 `json:"max_watts,omitempty"`
	CPUWatts  *float64 `json:"cpu_watts,omitempty"`
	GPUWatts  *float64 `json:"gpu_watts,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

// VRAMPercent 是显存占用率；总量为 0（探测不到）时返回 nil。
func (g *GPUStat) vramPercent() *float64 {
	if g == nil || !g.Available || g.Total == 0 {
		return nil
	}
	v := float64(g.Used) / float64(g.Total) * 100
	return &v
}
