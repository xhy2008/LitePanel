//go:build linux && cgo

package metrics

import (
	"fmt"
	"sync"
	"time"

	"github.com/NVIDIA/go-nvml/pkg/nvml"
)

// GPUSample 是一次显卡读数。显存、温度、功耗来自同一次 NVML 查询，
// 分成三个可选字段是因为它们可以单独缺失（老驱动没有功率接口）。
type GPUSample struct {
	Available   bool
	Name        string
	Used        uint64
	Total       uint64
	TempC       *float64
	PowerW      *float64
	PowerLimitW *float64
	Reason      string
}

// GPUSource 抽象显卡采样，唯一目的是让 SystemSource 在测试里能塞假数据：
// 真 NVML 只在这一台有卡的机器上有意义，而"功耗合成/显存百分比"这些
// 纯计算逻辑必须能被测。
type GPUSource interface {
	Sample() GPUSample
}

// nvmlGPU 是进程内唯一的 NVML 客户端。
//
// 三条都是踩过/设计文档点明的：
//   - Init 只做一次；失败（驱动没装、库找不到）不是错误而是"不可用 + 一句
//     人话"，面板绝不能因为探测不到显卡而起不来或崩掉（设计 5.4 降级路径）；
//   - 所有查询用一把互斥锁串行化：NVML 并发调用不保证线程安全；
//   - 失败后隔一会儿再重试 Init：驱动可能在面板之后被 modprobe 起来，
//     一次失败就永久灰掉的话，用户只能重启面板。
type nvmlGPU struct {
	mu          sync.Mutex
	ready       bool
	reason      string
	lastAttempt time.Time
}

const nvmlRetryInterval = 30 * time.Second

func newNVMLGPU() GPUSource { return &nvmlGPU{} }

// initLocked 尝试初始化。调用方必须持锁。
func (g *nvmlGPU) initLocked() bool {
	if g.ready {
		return true
	}
	if !g.lastAttempt.IsZero() && time.Since(g.lastAttempt) < nvmlRetryInterval {
		return false
	}
	g.lastAttempt = time.Now()
	if ret := nvml.Init(); ret != nvml.SUCCESS {
		g.reason = "NVML 初始化失败: " + nvml.ErrorString(ret)
		return false
	}
	g.ready = true
	g.reason = ""
	return true
}

// Sample 读 0 号卡。
//
// 多卡选择（设计 10 节的设置项）还没做：这里固定 index 0，并把它写进
// Name，用户至少能从"P104-100"看出读的是哪张。
func (g *nvmlGPU) Sample() GPUSample {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.initLocked() {
		return GPUSample{Reason: g.reason}
	}
	dev, ret := nvml.DeviceGetHandleByIndex(0)
	if ret != nvml.SUCCESS {
		g.ready = false // 卡被热拔/驱动重载：下一轮重新 Init
		return GPUSample{Reason: "取 0 号卡失败: " + nvml.ErrorString(ret)}
	}

	out := GPUSample{Available: true}
	if name, ret := dev.GetName(); ret == nvml.SUCCESS {
		out.Name = name
	}
	if mem, ret := dev.GetMemoryInfo(); ret == nvml.SUCCESS {
		out.Used, out.Total = mem.Used, mem.Total
	}
	if t, ret := dev.GetTemperature(nvml.TEMPERATURE_GPU); ret == nvml.SUCCESS {
		v := float64(t)
		out.TempC = &v
	}
	if p, ret := dev.GetPowerUsage(); ret == nvml.SUCCESS {
		v := float64(p) / 1000 // mW → W
		out.PowerW = &v
	}
	if l, ret := dev.GetPowerManagementLimit(); ret == nvml.SUCCESS {
		v := float64(l) / 1000
		out.PowerLimitW = &v
	}
	return out
}

// String 只用于日志与排障（nvmlGPU 会被嵌在源里）。
func (g *nvmlGPU) String() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ready {
		return "nvml:ready"
	}
	return fmt.Sprintf("nvml:down(%s)", g.reason)
}
