package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 搭一棵假 sysfs。只写用得到的文件：读不到的文件在实现里必须自己降级。
func fakeSysfs(t *testing.T, r *raplReader) string {
	t.Helper()
	root := t.TempDir()
	r.sysDir = root
	return root
}

func writeAt(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// raplPackage 写一个顶层 RAPL 域（intel-rapl:0），可选子域。
func raplPackage(t *testing.T, root, dir string, energy uint64, maxUW uint64, maxRange uint64) string {
	t.Helper()
	p := filepath.Join(root, "class", "powercap", dir)
	writeAt(t, filepath.Join(p, "name"), "package-0\n")
	writeAt(t, filepath.Join(p, "energy_uj"), uitoa(energy))
	if maxUW > 0 {
		writeAt(t, filepath.Join(p, "constraint_0_max_power_uw"), uitoa(maxUW))
	}
	if maxRange > 0 {
		writeAt(t, filepath.Join(p, "max_energy_range_uj"), uitoa(maxRange))
	}
	return p
}

func uitoa(v uint64) string {
	if v == 0 {
		return "0\n"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b) + "\n"
}

// 首轮只有上限、没有功率：没有基线就算不出瓦数，这是 CPU 差分同一个约定。
// 报 0W 会被读成"整机在睡觉"。
func TestRAPLFirstSampleHasNoWatts(t *testing.T) {
	r := newRAPLReader("")
	root := fakeSysfs(t, r)
	raplPackage(t, root, "intel-rapl:0", 1_000_000, 95_000_000, 65_532_610_987)

	got := r.Sample()
	if !got.Available {
		t.Fatalf("有 RAPL 域就该 available: %+v", got)
	}
	if got.CPUWatts != nil {
		t.Fatalf("首轮没有基线，不该给功率, got %v", *got.CPUWatts)
	}
	if got.MaxWatts == nil || *got.MaxWatts != 95 {
		t.Fatalf("上限应来自 constraint_0_max_power_uw(95W), got %v", got.MaxWatts)
	}
}

// 两块盘、两个 package 都要加：漏一个域，读数就少一半。
func TestRAPLWattsFromEnergyDelta(t *testing.T) {
	r := newRAPLReader("")
	root := fakeSysfs(t, r)
	p0 := raplPackage(t, root, "intel-rapl:0", 1_000_000, 95_000_000, 0)
	p1 := raplPackage(t, root, "intel-rapl:1", 2_000_000, 95_000_000, 0)

	r.Sample() // 建立基线

	// 1 秒后：p0 +30J，p1 +15J → 45W
	r.prevAt = time.Now().Add(-time.Second)
	writeAt(t, filepath.Join(p0, "energy_uj"), uitoa(31_000_000))
	writeAt(t, filepath.Join(p1, "energy_uj"), uitoa(17_000_000))

	got := r.Sample()
	if got.CPUWatts == nil {
		t.Fatal("第二轮应算出功率")
	}
	if w := *got.CPUWatts; w < 44 || w > 46 {
		t.Fatalf("功率应约 45W, got %.2f", w)
	}
}

// 子域（intel-rapl:0:0，name=core）已经包含在父域累计值里，再加一遍会让
// 功耗比插座读数还大。
func TestRAPLSubdomainsNotDoubleCounted(t *testing.T) {
	r := newRAPLReader("")
	root := fakeSysfs(t, r)
	p0 := raplPackage(t, root, "intel-rapl:0", 1_000_000, 95_000_000, 0)
	// 子域能量涨得和父域一样多：若被计入，读数会翻倍。
	sub := raplPackage(t, root, "intel-rapl:0:0", 500_000, 0, 0)

	r.Sample()
	r.prevAt = time.Now().Add(-time.Second)
	writeAt(t, filepath.Join(p0, "energy_uj"), uitoa(11_000_000))
	writeAt(t, filepath.Join(sub, "energy_uj"), uitoa(10_500_000))

	got := r.Sample()
	if got.CPUWatts == nil {
		t.Fatal("应算出功率")
	}
	if w := *got.CPUWatts; w > 12 {
		t.Fatalf("子域被重复计入: %.2fW（应 ≈10W）", w)
	}
}

// 能量计数器回绕时必须靠 max_energy_range_uj 补上，否则回绕那一帧会算出
// 一个负数或半个天花板的怪读数。
func TestRAPLWraparound(t *testing.T) {
	r := newRAPLReader("")
	root := fakeSysfs(t, r)
	const maxRange = 1_000_000
	p := raplPackage(t, root, "intel-rapl:0", 900_000, 0, maxRange)

	r.Sample()
	r.prevAt = time.Now().Add(-time.Second)
	// 从 900000 回绕到 100000：真实增量 = (1e6-9e5) + 1e5 = 2e5 µJ = 0.2J
	writeAt(t, filepath.Join(p, "energy_uj"), uitoa(100_000))

	got := r.Sample()
	if got.CPUWatts == nil {
		t.Fatal("回绕后仍应给功率")
	}
	if w := *got.CPUWatts; w < 0.19 || w > 0.21 {
		t.Fatalf("回绕增量算错: %.4fW（应 ≈0.2W）", w)
	}
}

// 真机上 /sys/class/powercap/intel-rapl:0 是**符号链接**（指向
// devices/virtual/powercap/...）。用 DirEntry.IsDir() 过滤会把所有 package
// 丢掉，功耗永远显示"没有 RAPL 域" —— 而假 sysfs 里是真目录，
// 所以这条只能靠专门造一个符号链接来钉住。
func TestRAPLFollowsSymlinkedPackageDir(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "devices", "virtual", "powercap", "intel-rapl", "intel-rapl:0")
	writeAt(t, filepath.Join(realDir, "energy_uj"), uitoa(1_000_000))
	writeAt(t, filepath.Join(realDir, "constraint_0_max_power_uw"), uitoa(95_000_000))
	linkRoot := filepath.Join(root, "class", "powercap")
	if err := os.MkdirAll(linkRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(linkRoot, "intel-rapl:0")); err != nil {
		t.Skipf("该文件系统不支持符号链接: %v", err)
	}

	r := newRAPLReader(root)
	got := r.Sample()
	if !got.Available {
		t.Fatalf("符号链接的 package 目录必须能读到: %+v", got)
	}
	if got.MaxWatts == nil || *got.MaxWatts != 95 {
		t.Fatalf("上限应为 95W, got %v", got.MaxWatts)
	}
}

func TestRAPLMissingIsUnavailable(t *testing.T) {
	r := newRAPLReader(t.TempDir())
	got := r.Sample()
	if got.Available || got.Reason == "" {
		t.Fatalf("没有 powercap 应不可用且带原因: %+v", got)
	}
}

// 停表后必须丢基线：否则恢复的第一帧会拿"停了几小时"的累计值当一秒算，
// 得到一个几千瓦的荒唐读数。
func TestRAPLResetDropsBaseline(t *testing.T) {
	r := newRAPLReader("")
	root := fakeSysfs(t, r)
	p := raplPackage(t, root, "intel-rapl:0", 1_000_000, 0, 0)
	r.Sample()
	r.Reset()
	r.prevAt = time.Now().Add(-time.Hour)
	writeAt(t, filepath.Join(p, "energy_uj"), uitoa(50_000_000))

	if got := r.Sample(); got.CPUWatts != nil {
		t.Fatalf("Reset 后首轮不该给功率, got %v", *got.CPUWatts)
	}
}

// ---------- CPU 温度 ----------

// 一颗 CPU 会报 Package id 0 + 每个核心一路。随便挑一路会让读数在
// 51~59°C 之间乱跳，用户想看的是一颗 CPU 的温度。
func TestCPUTempPrefersPackageOverCores(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "class", "hwmon", "hwmon0")
	writeAt(t, filepath.Join(dir, "name"), "coretemp\n")
	writeAt(t, filepath.Join(dir, "temp1_input"), uitoa(51000))
	writeAt(t, filepath.Join(dir, "temp1_label"), "Core 0\n")
	writeAt(t, filepath.Join(dir, "temp2_input"), uitoa(58000))
	writeAt(t, filepath.Join(dir, "temp2_label"), "Package id 0\n")

	got := readCPUTemp(root)
	if got == nil {
		t.Fatal("应读到温度")
	}
	if *got != 58 {
		t.Fatalf("应取 Package id 0(58°C), got %.0f", *got)
	}
}

// 没有 Package 标签时退到第一路（ARM 的 cpu_thermal 就是这样）。
func TestCPUTempFallsBackToFirstChannel(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "class", "hwmon", "hwmon0")
	writeAt(t, filepath.Join(dir, "name"), "cpu_thermal\n")
	writeAt(t, filepath.Join(dir, "temp1_input"), uitoa(42000))

	got := readCPUTemp(root)
	if got == nil || *got != 42 {
		t.Fatalf("应退到第一路 42°C, got %v", got)
	}
}

// 别的 hwmon（nvme/网卡）的温度不是 CPU 温度：拿它顶替就是撒谎。
func TestCPUTempIgnoresUnrelatedChips(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "class", "hwmon", "hwmon0")
	writeAt(t, filepath.Join(dir, "name"), "nvme\n")
	writeAt(t, filepath.Join(dir, "temp1_input"), uitoa(70000))

	if got := readCPUTemp(root); got != nil {
		t.Fatalf("nvme 的温度不能当 CPU 温度, got %v", *got)
	}
}

// ---------- 整机功耗合成 ----------

func TestComposePowerSumsCPUAndGPU(t *testing.T) {
	cpu, gpu := 90.0, 60.0
	lim, limGPU := 95.0, 180.0
	got := composePower(
		PowerSample{Available: true, CPUWatts: &cpu, MaxWatts: &lim},
		&GPUSample{Available: true, PowerW: &gpu, PowerLimitW: &limGPU},
	)
	if !got.Available || got.Watts == nil || *got.Watts != 150 {
		t.Fatalf("整机功耗应为 150W: %+v", got)
	}
	if got.MaxWatts == nil || *got.MaxWatts != 275 {
		t.Fatalf("满环参考应为 275W(95+180): %v", got.MaxWatts)
	}
	if *got.CPUWatts != 90 || *got.GPUWatts != 60 {
		t.Fatalf("两部分要分别保留给副读数: %+v", got)
	}
}

// 只有 CPU 部分时也要出数，但绝不能把 95W 说成整机。
func TestComposePowerCPUOnly(t *testing.T) {
	cpu := 88.0
	got := composePower(PowerSample{Available: true, CPUWatts: &cpu}, &GPUSample{Reason: "no nvml"})
	if !got.Available || *got.Watts != 88 {
		t.Fatalf("只有 CPU 也应出数: %+v", got)
	}
	if got.GPUWatts != nil {
		t.Fatal("GPU 没测到就不该编一个 GPUWatts")
	}
}

func TestComposePowerNothingIsUnavailable(t *testing.T) {
	got := composePower(PowerSample{Reason: "没有 RAPL"}, &GPUSample{Reason: "no nvml"})
	if got.Available || got.Reason == "" {
		t.Fatalf("全都测不到时不可用且带原因: %+v", got)
	}
}

// 显存读数：总量为 0（探测失败）时没有百分比，但显卡本身仍算可用。
func TestGPUStatVRAMPercent(t *testing.T) {
	used, total := uint64(2e9), uint64(8e9)
	g := toGPUStat(GPUSample{Available: true, Used: used, Total: total})
	if g.VRAMPct == nil || *g.VRAMPct != 25 {
		t.Fatalf("显存占用应为 25%%: %v", g.VRAMPct)
	}

	zero := toGPUStat(GPUSample{Available: true})
	if zero.VRAMPct != nil {
		t.Fatal("总量未知时不该编一个 0%")
	}
}

func TestGPUStatUnavailableCarriesReason(t *testing.T) {
	g := toGPUStat(GPUSample{Reason: "驱动未加载"})
	if g.Available || g.Reason != "驱动未加载" {
		t.Fatalf("不可用要原样带原因: %+v", g)
	}
}
