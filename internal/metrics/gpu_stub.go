//go:build !(linux && cgo)

package metrics

// GPU 采样在没有 cgo 的构建里拿不到（NVML 是 C 库）。
//
// 保留一个"不可用 + 一句话"的桩，而不是让整个 metrics 包在 android/
// 纯 Go 构建里编译不过：设计 5.4 的降级路径本来就要求 GPU 缺席时面板
// 照常工作，这里只是把"缺席"的原因说得具体一点。
func newNVMLGPU() GPUSource { return stubGPU{} }

type stubGPU struct{}

func (stubGPU) Sample() GPUSample {
	return GPUSample{Reason: "该构建未启用 cgo，读不到 NVML"}
}
