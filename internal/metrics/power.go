package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultSysDir 是 sysfs 根。powercap/hwmon 都在它下面；抽出来只是为了
// 让测试能指向一棵假 sysfs，而不是真去读测试机的传感器。
const DefaultSysDir = "/sys"

// PowerSample 是一次「整机功耗」的原始读数。
//
// Watts/MaxWatts 用指针：读不到就是未知（前端画 --），不用 0 表示 ——
// 0W 会被读成"整机在睡觉"。
type PowerSample struct {
	Available bool
	CPUWatts  *float64 // 处理器封装功率（Intel RAPL package）
	MaxWatts  *float64 // 满环参考值：RAPL 封装上限（+ 显卡上限由上层合成）
	Reason    string
}

// raplReader 读 Intel RAPL（/sys/class/powercap/intel-rapl:N）的累计能量，
// 两次读取差分出功率。
//
// 为什么是 RAPL 而不是 IPMI/智能插座：这台机器没有 BMC，RAPL 是唯一
// 免硬件、免 root 额外权限就能拿到的功耗来源（Ivy Bridge 起就有 package
// 域）。它只覆盖 CPU 封装，盘/风扇/VRM 损耗都不在里面 —— 所以上面的
// 名字是"可测部分"，显卡功耗由 gpu 采样单独加上，前端会把两部分都写出来。
//
// 语义边界（照实说，别让用户以为这是插座读数）：
//   - RAPL 的 energy_uj 是累计值，会回绕（max_energy_range_uj）；
//   - 停表（无人订阅）期间累计值照走，所以基线必须能 Reset，
//     否则恢复后第一帧会算出一个跨了几小时的平均值。
type raplReader struct {
	sysDir string

	mu     sync.Mutex
	prev   map[string]uint64 // 每个 package 上一次的 energy_uj
	prevAt time.Time
	primed bool
}

func newRAPLReader(sysDir string) *raplReader {
	return &raplReader{sysDir: sysDir}
}

// powercapRoot 返回 <sys>/class/powercap。没有 powercap 子系统时返回空串。
func (r *raplReader) powercapRoot() string {
	p := filepath.Join(r.sysDir, "class", "powercap")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// packages 列出**顶层** package 目录（intel-rapl:N）。
//
// 必须排除子域（intel-rapl:N:M，name=core/uncore/dram）：它们已经包含在
// 父域的累计值里，一起加会重复计数 —— 得到的瓦数能比插座读数还大。
func (r *raplReader) packages() []string {
	root := r.powercapRoot()
	if root == "" {
		return nil
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		// 顶层目录名形如 intel-rapl:0；子域是 intel-rapl:0:0。
		if strings.Count(e.Name(), ":") != 1 {
			continue
		}
		p := filepath.Join(root, e.Name())
		// 不能用 e.IsDir()：sysfs 里这些"目录"其实是指向 devices/ 的
		// **符号链接**，ReadDir 报的是 ModeSymlink，IsDir() 为 false ——
		// 那一下就把所有 package 都过滤掉了，功耗永远显示"没有 RAPL 域"。
		// （假 sysfs 用的是真目录，所以只有真机上才复现。）
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			continue
		}
		out = append(out, p)
	}
	return out
}

func readUintFile(p string) (uint64, bool) {
	b, err := os.ReadFile(p)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// Sample 采一轮。首轮只建立基线，Watts 为 nil（与 CPU 差分同一个约定）。
func (r *raplReader) Sample() PowerSample {
	pkgs := r.packages()
	if len(pkgs) == 0 {
		return PowerSample{Reason: "没有 RAPL 功耗域（/sys/class/powercap 为空）"}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	cur := make(map[string]uint64, len(pkgs))
	var maxW float64
	haveMax := false
	for _, dir := range pkgs {
		e, ok := readUintFile(filepath.Join(dir, "energy_uj"))
		if !ok {
			continue
		}
		cur[dir] = e
		if uw, ok := readUintFile(filepath.Join(dir, "constraint_0_max_power_uw")); ok && uw > 0 {
			maxW += float64(uw) / 1e6
			haveMax = true
		}
	}
	if len(cur) == 0 {
		return PowerSample{Reason: "RAPL 域存在但 energy_uj 读不出来"}
	}

	out := PowerSample{Available: true}
	if haveMax {
		v := maxW
		out.MaxWatts = &v
	}

	if !r.primed || r.prev == nil || now.Sub(r.prevAt) <= 0 {
		r.prev, r.prevAt, r.primed = cur, now, true
		return out // 首轮：只有上限，没有功率
	}

	dt := now.Sub(r.prevAt).Seconds()
	var delta float64
	for dir, e := range cur {
		prev, ok := r.prev[dir]
		if !ok || e < prev {
			// 能量计数器回绕：max_energy_range_uj 是它的量程。
			// 少这一步，回绕那一帧会算出一个负数或半个天花板值的怪读数。
			if maxRange, ok := readUintFile(filepath.Join(dir, "max_energy_range_uj")); ok && e < prev {
				delta += float64(maxRange-prev) + float64(e)
				continue
			}
			continue // 这个域本轮没基线：不给它算，别的域照旧
		}
		delta += float64(e - prev)
	}
	r.prev, r.prevAt = cur, now

	w := delta / 1e6 / dt
	if w < 0 {
		w = 0
	}
	out.CPUWatts = &w
	return out
}

// Reset 丢掉基线（采集器停表时调用）。
func (r *raplReader) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prev = nil
	r.primed = false
}
