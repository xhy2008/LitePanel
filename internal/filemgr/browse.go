package filemgr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gabriel-vasile/mimetype"
)

// 目录列举（设计 8.1）。

// ErrNotDirectory：路径存在但不是目录。API 映射 400 —— 它不是"写错了
// 格式"（ErrBadPath）也不是"没了"（fs.ErrNotExist → 404），是第三件事：
// 用户对一个文件执行了"进入目录"。
var ErrNotDirectory = errors.New("不是目录")

// 分页默认值。上限 5000 是护栏不是优化：size 排序的 entries 构造与
// JSON 序列化必须被夹住（全量 stat 是另一回事，见下）。
const (
	DefaultPageSize = 500
	MaxPageSize     = 5000
)

// 排序键。取值即 API 的 ?sort= 参数；未知取值按 SortName 处理，
// 不报错 —— 书签里的旧参数不该让页面打不开。
const (
	SortName  = "name"
	SortSize  = "size"
	SortMtime = "mtime"
	SortType  = "type"
)

// Entry 一个目录项。字段与前端一一对照，snake_case_tag 是 HTTP/WS
// 共用的对外契约。
type Entry struct {
	Name string `json:"name"`
	// Path 只在 /api/fs/stat 里填。列表条目不填：一页 500 条各自重复
	// 同一个目录前缀，是白扔的字节；前端本来就知道自己在哪个目录。
	Path  string `json:"path,omitempty"`
	IsDir bool   `json:"is_dir"`
	// IsSymlink 让前端给链接加角标。IsDir 对"指向目录的链接"是 false
	// —— 它是链接，进去之后才是目录。双击仍然能进（AbsClean 会解析），
	// 但界面必须让用户看出这是链接：指向别的分区的链接如果不标出来，
	// 用户会以为自己还在当前分区里。
	IsSymlink bool  `json:"is_symlink"`
	Size      int64 `json:"size"`
	// MTime unix 秒。不用 RFC3339：前端只拿它排序与显示相对时间，
	// 秒在 12GB 机器的 JSON 体积上比完整时间戳小一半。
	MTime int64 `json:"mtime"`
	// Mode 走 fs.FileMode 的 String 形态（"-rw-r--r--"）：属性对话框
	// 直接显示，chmod 是 M6 之后的事，这里先只读。
	MIME string `json:"mime"` // 按内容识别，用于挑图标/预览
	Mode string `json:"mode"`
	// IsArchive 表示这是一个可进入浏览的压缩包文件（目前支持 ZIP）。
	// 前端据此把点击行为从“查看/提示”改成“进入虚拟目录”。
	IsArchive bool `json:"is_archive,omitempty"`
}

// ListPage 一页列表。Path 回显解析后的绝对路径：前端面包屑用它，
// 而不是自己信发出去的参数（符号链接会让两者指向不同东西）。
type ListPage struct {
	Path  string `json:"path"`
	Page  int    `json:"page"`
	Size  int    `json:"size"`
	Total int    `json:"total"`
	// Dirs / Files 是过滤后整个目录的文件夹数与文件数（不是本页）。
	// 前端顶部要显示当前目录的文件（夹）数量，不能只数已加载的那一页。
	Dirs    int     `json:"dirs"`
	Files   int     `json:"files"`
	Entries []Entry `json:"entries"`
	// Archive 表示当前列表来自压缩包内部（虚拟目录）。前端据此禁止
	// 上传等不适用于压缩包的操作，并调整删除确认文案。
	Archive bool `json:"archive,omitempty"`
}

// ListOptions 列举参数。零值 = 默认页、按名称、不显示隐藏。
type ListOptions struct {
	Hidden bool
	Sort   string
	Desc   bool
	Page   int
	Size   int
}

// List 列出一个目录的一页。
//
// 性能契约（验收条款：10 万目录首屏 ≤500ms）：
//   - 按名称类型排序**不需要 stat 任何条目**：fs.ReadDir 的 DirEntry
//     自带类型，隐藏过滤和两个排序键都只用名字。stat 只发生在
//     当前页的 entries 上（≤500 次）。
//   - 按 size/mtime 排序必须 stat 全量：不 stat 就不知道谁大，分页
//     救不了这个。这是排序键的固有代价，不是实现偷懒 —— 所以循环
//     每一步都检查 ctx，用户切走之后旧请求不能继续抢磁盘。
func List(ctx context.Context, dir string, opts ListOptions) (ListPage, error) {
	// 入口检查，不是礼貌：测试用"已取消的 ctx + 3 条目的目录"钉这条。
	// 只在 stat 循环里检查的话，小目录根本进不了那个分支，取消的旧
	// 请求就会把自己的工作做完。
	if err := ctx.Err(); err != nil {
		return ListPage{}, err
	}
	full, err := AbsClean(dir)
	if err != nil {
		return ListPage{}, err
	}
	switch fi, err := os.Stat(full); {
	case err != nil:
		return ListPage{}, err // fs.ErrNotExist / fs.ErrPermission 原样上抛，errors.Is 保住
	case !fi.IsDir():
		return ListPage{}, fmt.Errorf("%w: %s", ErrNotDirectory, full)
	}
	des, err := os.ReadDir(full)
	if err != nil {
		return ListPage{}, err
	}

	rows := make([]row, 0, len(des))
	for _, de := range des {
		name := de.Name()
		if !opts.Hidden && strings.HasPrefix(name, ".") {
			continue
		}
		// IsDir/IsSymlink 取 readdir 的目录项_type_，一次系统调用都不多花：
		// DirEntry.Type() 对符号链接返回 ModeSymlink，于是"指向目录的链接"
		// 在这里是 IsDir=false / IsSymlink=true。不跟到目标是有意的（见
		// Entry.IsSymlink）。
		t := de.Type()
		r := row{name: name, isDir: t.IsDir(), isLink: t&fs.ModeSymlink != 0, key: foldKey(name)}
		if opts.Sort == SortType {
			r.ext = extOf(name)
		}
		rows = append(rows, r)
	}
	// 可见总数：隐藏文件不算。分页器拿 Total 算页数，把不可见的算进去
	// 会造出一批永远为空的尾页。
	total := len(rows)
	dirs, files := 0, 0
	for _, r := range rows {
		if r.isDir {
			dirs++
		} else {
			files++
		}
	}

	page, size := clampPaging(opts.Page, opts.Size)
	sortRows(rows, opts.Sort, opts.Desc)

	// 全量排序键（size/mtime）必须在此刻 stat；名称/类型只 stat 本页。
	if needsStat(opts.Sort) {
		if err := lstatRows(ctx, full, rows); err != nil {
			return ListPage{}, err
		}
		// stat 完再排：size/mtime 的值此刻才有
		sortRows(rows, opts.Sort, opts.Desc)
	}

	lo := (page - 1) * size
	if lo > total {
		lo = total
	}
	hi := lo + size
	if hi > total {
		hi = total
	}
	pageRows := rows[lo:hi]
	if !needsStat(opts.Sort) {
		if err := lstatRows(ctx, full, pageRows); err != nil {
			return ListPage{}, err
		}
	}
	// 类型由文件内容识别（mimetype），不靠扩展名推断。只对本页条目做：
	// 一页最多 500 个文件，本页之外不碰内容。
	//
	// 并发识别：每个文件都要 open+read 头几百字节，500 个图片/视频在
	// 机械盘或冷缓存上是 500 次串行随机读，打开目录会长时间转圈。
	// 有界并发（16）把等待压到原来的 1/16 左右，同时给磁盘队列留护栏。
	if err := fillMIMEs(ctx, full, pageRows); err != nil {
		return ListPage{}, err
	}
	entries := make([]Entry, 0, len(pageRows))
	for _, r := range pageRows {
		e := r.entry()
		e.IsArchive = !r.isDir && (baseMediaType(r.mime) == "application/zip" || strings.EqualFold(filepath.Ext(r.name), ".zip"))
		entries = append(entries, e)
	}
	return ListPage{Path: full, Page: page, Size: size, Total: total, Dirs: dirs, Files: files, Entries: entries}, nil
}

func needsStat(sortKey string) bool {
	return sortKey == SortSize || sortKey == SortMtime
}

func clampPaging(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = DefaultPageSize
	}
	if size > MaxPageSize {
		size = MaxPageSize
	}
	return page, size
}

type row struct {
	name string
	// key/ext 在扫目录时算一次。排序每轮比较都要 key，10 万条目下
	// 现场算等于 170 万次折叠；预计算只花 10 万次，且常见名字零分配。
	key   string
	ext   string
	isDir bool
	// isLink 来自 readdir 的目录项类型，不额外起系统调用。
	isLink bool
	size   int64
	mtime  time.Time
	mode   fs.FileMode
	mime   string
}

func (r row) entry() Entry {
	e := Entry{Name: r.name, IsDir: r.isDir, IsSymlink: r.isLink, Size: r.size, Mode: r.mode.String()}
	if e.Mode == "" {
		// 连 Lstat 都没成功的条目（readdir 之后被删）：拼一个目录项类型
		// 给的最小心智形态，而不是空串 —— 前端的权限列直接显示这个串，
		// 空串看起来像数据坏了。
		e.Mode = "---------"
	}
	if !r.mtime.IsZero() {
		e.MTime = r.mtime.Unix()
	}
	e.MIME = r.mime
	return e
}

// statRows 用 **Lstat** 填 size/mtime/mode。
//
// 为什么不是 Stat：Stat 会跟随符号链接，于是链接条目的 size 报的是
// **目标**的字节数 —— 用户按 size 排序时把一个 20 字节的链接当成它指向
// 的 20GB 文件；mode 报目标的权限位，用户以为 chmod 改错了地方。
// Lstat 报链接自身（size = 目标路径字符串长度，mode 以 L 开头），
// 与 ls -l 的显示一致，也和 IsSymlink 自洽。
//
// 副作用是"悬空链接"在这里是**成功**的（Lstat 不碰目标），所以它的
// size 是目标路径长度而不是 0。
func lstatRows(ctx context.Context, dir string, rows []row) error {
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		fi, err := os.Lstat(filepath.Join(dir, rows[i].name))
		if err != nil {
			// 单个条目失败绝不拖垮整页：列一半的目录比整页 500 有用。
			// 走到这里通常意味着条目在 readdir 之后就被删了 —— 保留它在
			// 列表里（size/mtime 为零值），用户看得见才删得掉、也才知道
			// 列表不是最新的。
			continue
		}
		rows[i].size = fi.Size()
		rows[i].mtime = fi.ModTime()
		rows[i].mode = fi.Mode()
	}
	return nil
}

func sortRows(rows []row, sortKey string, desc bool) {
	cmp := func(a, b row) int {
		// 目录恒在前，与 desc 无关：翻转会把文件夹淹进文件堆里，
		// 而"找目录"是文件页第一动作。
		if a.isDir != b.isDir {
			if a.isDir {
				return -1
			}
			return 1
		}
		var c int
		switch sortKey {
		case SortSize:
			c = cmpInt64(a.size, b.size)
		case SortMtime:
			c = a.mtime.Compare(b.mtime)
		case SortType:
			c = strings.Compare(a.ext, b.ext)
		}
		// size/mtime 相等（比如同批 touch 的文件）退回名字：没有这一层，
		// 两页之间同键条目的相对顺序不稳定，翻页会看到条目跳动重复。
		if c == 0 {
			c = strings.Compare(a.key, b.key)
		}
		if c == 0 { // 折叠后同名（README.md / readme.md）时按字节，保证全序
			c = strings.Compare(a.name, b.name)
		}
		if desc {
			return -c
		}
		return c
	}
	slices.SortFunc(rows, cmp)
}

// foldKey 名字的大小写折叠排序键。
//
// 为什么预计算而不是边比边折叠：10 万条目的排序要做约 170 万次比较，
// 无论每次比较是 ToLower（分配两个串）还是逐 rune 解码（不分配但每轮
// 重新解码），都是 49ms 量级；预计算把解码次数从 O(n log n) 压到 O(n)。
//
// 纯 ASCII 无大写的名字**原样返回**（不分配）。服务器磁盘上的大多数
// 文件名就是这个形态，于是绝大多数条目一分钱不花。
//
// 语义与 strings.ToLower 逐 rune 等价；仅当单个大写 rune 折叠成多个
// 小写 rune 时（U+0130 之类生僻字符）与 ToLower 的整体结果有差异，
// 那种名字仍得到确定且自洽的次序，页面不会因此乱。
func foldKey(name string) string {
	var buf []byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			if buf == nil {
				buf = append(buf, name[:i]...)
			}
			buf = append(buf, c+('a'-'A'))
			continue
		}
		if buf != nil {
			buf = append(buf, c)
			continue
		}
		if c >= utf8.RuneSelf { // 非 ASCII：交给 strings.ToLower 整串处理
			return strings.ToLower(name)
		}
	}
	if buf == nil {
		return name
	}
	return string(buf)
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// extOf 是"按类型排序"用的文件名后缀键（小写含点）。
//
// 注意它只用于排序，不参与任何类型判定：类型一律由 mimeOfPath 按内容
// 识别。排序不能在 10 万条目的目录里为每条打开文件读内容，所以这里按
// 文件名后缀排 —— 同一后缀天然聚在一起，已经满足"按类型浏览"的目的。
func extOf(name string) string {
	return strings.ToLower(filepath.Ext(name))
}

// mimeWorkers 是本页 MIME 识别的最大并发数。
const mimeWorkers = 16

// fillMIMEs 并发填充 pageRows[i].mime，保持行序不变。
//
// ctx 取消时必须收手：旧目录请求不能在用户切走后继续把 500 个文件读完，
// 否则切目录越快、后台磁盘读反而越多。每个 worker 写的是不同下标的
// 结构体字段，互不重叠，不需要额外锁。
func fillMIMEs(ctx context.Context, dir string, rows []row) error {
	if len(rows) == 0 {
		return ctx.Err()
	}
	workers := min(mimeWorkers, len(rows))
	if workers == 1 {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows[0].mime = mimeOfPath(filepath.Join(dir, rows[0].name), rows[0].isDir)
		return nil
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	indexes := make(chan int)
	var wg sync.WaitGroup
	var errOnce sync.Once
	var firstErr error
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range indexes {
				if err := workCtx.Err(); err != nil {
					errOnce.Do(func() { firstErr = err })
					return
				}
				rows[i].mime = mimeOfPath(filepath.Join(dir, rows[i].name), rows[i].isDir)
			}
		}()
	}

feed:
	for i := range rows {
		select {
		case indexes <- i:
		case <-workCtx.Done():
			errOnce.Do(func() { firstErr = workCtx.Err() })
			break feed
		}
	}
	close(indexes)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// mimeOfPath 用 mimetype 按文件内容识别类型（不是扩展名）。
//
// 目录不打开（内容是空，不该被判成 text/plain）；识别失败（悬空链接、
// 权限不足）退回 application/octet-stream —— 与前端的"未知"图标一致。
//
// **只读普通文件**：FIFO/套接字/字符设备在 open/read 时会阻塞（/tmp 里
// 的命名管道会让整个列表请求永远挂住）。先用 Stat 判类型，符号链接指向
// 普通文件仍然照常识别。
func mimeOfPath(path string, isDir bool) string {
	if isDir {
		return "inode/directory"
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "application/octet-stream"
	}
	m, err := mimetype.DetectFile(path)
	if err != nil {
		return "application/octet-stream"
	}
	return m.String()
}
