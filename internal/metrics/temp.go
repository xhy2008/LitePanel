package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CPU 温度的 hwmon 驱动名白名单：只有这几个是"处理器封装/核心温度"，
// 其它 hwmon（nvme、amdgpu、网卡）的温度读出来当 CPU 温度就是撒谎。
var cpuTempDrivers = map[string]bool{
	"coretemp":     true, // Intel
	"k10temp":      true, // AMD
	"zenpower":     true, // AMD（第三方驱动，老机器常见）
	"x86_pkg_temp": true, // 通用封装传感器
	"cpu_thermal":  true, // ARM
}

// readCPUTemp 从 hwmon 读处理器温度（摄氏度）。
//
// 优先读带 "Package id 0" / "Tctl" 标签的那一路：coretemp 会把每个核心
// 单独报一遍（Core 0..7），随便挑一路会让读数在 51~59°C 之间乱跳，
// 而用户想看的是一颗 CPU 的温度。
func readCPUTemp(sysDir string) *float64 {
	dirs, err := filepath.Glob(filepath.Join(sysDir, "class", "hwmon", "hwmon*"))
	if err != nil {
		return nil
	}
	for _, hw := range dirs {
		name := strings.TrimSpace(readTextFile(filepath.Join(hw, "name")))
		if !cpuTempDrivers[name] {
			continue
		}
		if v := pickTemp(hw); v != nil {
			return v
		}
	}
	return nil
}

func pickTemp(hw string) *float64 {
	inputs, _ := filepath.Glob(filepath.Join(hw, "temp*_input"))
	var fallback *float64
	for _, in := range inputs {
		base := strings.TrimSuffix(in, "_input")
		label := readTextFile(base + "_label")
		milli, ok := readIntFile(in)
		if !ok || milli == 0 {
			continue
		}
		c := float64(milli) / 1000
		if strings.Contains(label, "Package id") || strings.Contains(label, "Tctl") {
			return &c
		}
		if fallback == nil {
			fallback = &c
		}
	}
	return fallback
}

func readTextFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func readIntFile(p string) (int64, bool) {
	s := strings.TrimSpace(readTextFile(p))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// composePower 把"能测到的部分"合成整机功耗。
//
// 合而不是各显示各的：用户要的是"这台机器在吃多少电"，不是两张卡。
// 但缺一项时不能装作什么都没缺 —— Reason 会写清哪部分没测到，前端
// 在副读数里只写测到的部分（CPU 95W 缺显卡时不要显示成整机 95W 的样子）。
func composePower(rapl PowerSample, gpu *GPUSample) *PowerStat {
	out := &PowerStat{}
	var sum float64
	var maxSum float64
	have := false
	haveMax := false

	if rapl.Available && rapl.CPUWatts != nil {
		v := *rapl.CPUWatts
		out.CPUWatts = &v
		sum += v
		have = true
	}
	if rapl.MaxWatts != nil {
		maxSum += *rapl.MaxWatts
		haveMax = true
	}
	if gpu != nil && gpu.Available && gpu.PowerW != nil {
		v := *gpu.PowerW
		out.GPUWatts = &v
		sum += v
		have = true
	}
	if gpu != nil && gpu.PowerLimitW != nil {
		maxSum += *gpu.PowerLimitW
		haveMax = true
	}

	if !have {
		out.Reason = rapl.Reason
		if out.Reason == "" {
			out.Reason = "没有可用的功耗来源"
		}
		return out
	}
	out.Available = true
	out.Watts = &sum
	if haveMax {
		out.MaxWatts = &maxSum
	}
	return out
}
