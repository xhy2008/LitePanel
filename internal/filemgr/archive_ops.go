package filemgr

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// 压缩包写操作与解压缩。所有修改都遵循“读原包 → 写同目录临时文件 → 原子
// rename 覆盖”的流程；任何一个条目处理失败就丢弃临时文件，原包保持不动。

// zipOut 是重写 ZIP 时的一个输出条目。可以是原样复制（src）、来自新内容
// （hasData）、来自磁盘文件（realPath）或目录条目。
type zipOut struct {
	rawName  string // 未规范化/不安全的原名（原样保留）
	name     string // 规范化后的包内路径；空串代表不安全原条目
	isDir    bool
	src      *zip.File
	header   *zip.FileHeader
	hasData  bool
	data     []byte
	realPath string
	mode     fs.FileMode
	modTime  time.Time
}

func (o zipOut) outName() string {
	if o.name != "" {
		if o.isDir && !strings.HasSuffix(o.name, "/") {
			return o.name + "/"
		}
		return o.name
	}
	return o.rawName
}

func zipOutsFrom(zrc *zip.ReadCloser) []zipOut {
	out := make([]zipOut, 0, len(zrc.File))
	for _, f := range zrc.File {
		name, isDir, ok := normalizeZipName(f.Name)
		o := zipOut{rawName: f.Name, isDir: zipEntryIsDir(f), src: f}
		if ok {
			o.name = name
			o.isDir = isDir
		}
		out = append(out, o)
	}
	return out
}

func writeZipOuts(ctx context.Context, tmp *os.File, outs []zipOut) error {
	zw := zip.NewWriter(tmp)
	for _, o := range outs {
		if err := ctx.Err(); err != nil {
			return err
		}
		outName := o.outName()
		if o.src != nil && !o.hasData && o.realPath == "" {
			hdr := o.src.FileHeader
			hdr.Name = outName
			if o.isDir && !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
			if !o.modTime.IsZero() {
				hdr.Modified = o.modTime
			}
			w, err := zw.CreateHeader(&hdr)
			if err != nil {
				return fmt.Errorf("写入压缩包条目 %q 失败: %w", hdr.Name, err)
			}
			if !o.isDir {
				rc, err := o.src.Open()
				if err != nil {
					return fmt.Errorf("%w: 打开条目 %q 失败: %v", ErrBadArchive, o.name, err)
				}
				_, cerr := io.Copy(w, rc)
				rc.Close()
				if cerr != nil {
					return fmt.Errorf("写入压缩包条目 %q 失败: %w", o.name, cerr)
				}
			}
			continue
		}
		var hdr zip.FileHeader
		if o.header != nil {
			hdr = *o.header
			hdr.Name = outName
			// 旧头里的 CRC/尺寸属于旧内容，改成新内容后必须清掉，
			// 否则 CreateHeader 会按旧值写中央目录。
			hdr.CRC32 = 0
			hdr.CompressedSize64 = 0
			hdr.UncompressedSize64 = 0
		} else {
			hdr = zip.FileHeader{Name: outName}
			mod := o.modTime
			if mod.IsZero() {
				mod = time.Now()
			}
			hdr.Modified = mod
			mode := o.mode
			if mode == 0 {
				if o.isDir {
					mode = fs.ModeDir | 0o755
				} else {
					mode = 0o644
				}
			}
			hdr.SetMode(mode)
		}
		if o.isDir {
			hdr.Method = zip.Store
			if !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
		} else {
			hdr.Method = zip.Deflate
			hdr.Name = strings.TrimSuffix(hdr.Name, "/")
			if !o.modTime.IsZero() {
				hdr.Modified = o.modTime
			}
		}
		w, err := zw.CreateHeader(&hdr)
		if err != nil {
			return fmt.Errorf("创建压缩包条目 %q 失败: %w", hdr.Name, err)
		}
		if o.isDir {
			continue
		}
		if o.hasData {
			if _, err := w.Write(o.data); err != nil {
				return fmt.Errorf("写入压缩包条目 %q 失败: %w", o.name, err)
			}
			continue
		}
		if o.realPath != "" {
			f, err := os.Open(o.realPath)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(w, f)
			f.Close()
			if cerr != nil {
				return fmt.Errorf("写入压缩包条目 %q 失败: %w", o.name, cerr)
			}
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("收尾压缩包失败: %w", err)
	}
	return nil
}

// rewriteZip 在 archiveMu 保护下重写压缩包。
func (s *Service) rewriteZip(ctx context.Context, archive string, build func(orig []zipOut) ([]zipOut, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.archiveMu.Lock()
	defer s.archiveMu.Unlock()
	zrc, err := openZipFile(archive)
	if err != nil {
		return err
	}
	defer zrc.Close()
	orig := zipOutsFrom(zrc)
	outs, err := build(orig)
	if err != nil {
		return err
	}
	fi, err := os.Stat(archive)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(archive), ".litepanel-zip-*")
	if err != nil {
		return fmt.Errorf("创建压缩包临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := writeZipOuts(ctx, tmp, outs); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, fi.Mode().Perm()); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, archive); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	_ = zrc.Close()
	return nil
}

func normalizeInnerOrErr(vp zipArchivePath) (string, error) {
	inner := strings.Trim(vp.inner, "/")
	if inner == "" {
		return "", fmt.Errorf("%w: 空压缩包路径", ErrBadPath)
	}
	ci := path.Clean(inner)
	if ci == "." || ci == ".." || strings.HasPrefix(ci, "../") || strings.HasPrefix(ci, "/") {
		return "", fmt.Errorf("%w: 压缩包路径 %q 不合法", ErrBadPath, inner)
	}
	return ci, nil
}

func zipNamesHas(outs []zipOut, name string) (exists bool, isDir bool) {
	for _, o := range outs {
		if o.name == "" {
			continue
		}
		if o.name == name {
			return true, o.isDir
		}
		if strings.HasPrefix(o.name, name+"/") {
			exists, isDir = true, true
		}
	}
	return exists, isDir
}

func zipAncestorIsFile(outs []zipOut, name string) bool {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		anc := strings.Join(parts[:i], "/")
		for _, o := range outs {
			if o.name == anc && !o.isDir {
				return true
			}
		}
	}
	return false
}

func (s *Service) mkdirArchive(ctx context.Context, vp zipArchivePath) error {
	target, err := normalizeInnerOrErr(vp)
	if err != nil {
		return err
	}
	return s.rewriteZip(ctx, vp.archive, func(orig []zipOut) ([]zipOut, error) {
		if exists, _ := zipNamesHas(orig, target); exists {
			return nil, fmt.Errorf("%w: %s", ErrExists, vp.display())
		}
		if zipAncestorIsFile(orig, target) {
			return nil, fmt.Errorf("%w: 父路径是文件", ErrNotDirectory)
		}
		out := append([]zipOut{}, orig...)
		out = append(out, zipOut{
			name: target, isDir: true, mode: fs.ModeDir | 0o755, modTime: time.Now(),
		})
		return out, nil
	})
}

func (s *Service) renameArchive(ctx context.Context, from, to zipArchivePath) error {
	if from.archive != to.archive {
		return fmt.Errorf("%w: 不支持跨压缩包重命名", ErrBadPath)
	}
	fromInner, err := normalizeInnerOrErr(from)
	if err != nil {
		return err
	}
	toInner, err := normalizeInnerOrErr(to)
	if err != nil {
		return err
	}
	if fromInner == toInner {
		return fmt.Errorf("%w: 源与目标相同 (%s)", ErrBadPath, from.display())
	}
	if strings.HasPrefix(toInner, fromInner+"/") {
		return fmt.Errorf("%w: 不能把 %s 移动到它自己之内", ErrBadPath, fromInner)
	}
	return s.rewriteZip(ctx, from.archive, func(orig []zipOut) ([]zipOut, error) {
		matched := false
		matchedIdx := make(map[int]bool)
		for i, o := range orig {
			if o.name == "" {
				continue
			}
			if o.name == fromInner || strings.HasPrefix(o.name, fromInner+"/") {
				matched = true
				matchedIdx[i] = true
			}
		}
		if !matched {
			return nil, fmt.Errorf("%w: %s", fs.ErrNotExist, from.display())
		}
		if zipAncestorIsFile(orig, toInner) {
			return nil, fmt.Errorf("%w: 目标父路径是文件", ErrNotDirectory)
		}
		for i, o := range orig {
			if o.name == "" || matchedIdx[i] {
				continue
			}
			if o.name == toInner || strings.HasPrefix(o.name, toInner+"/") {
				return nil, fmt.Errorf("%w: %s", ErrExists, to.display())
			}
		}
		outs := make([]zipOut, 0, len(orig))
		for i, o := range orig {
			if matchedIdx[i] {
				suffix := strings.TrimPrefix(o.name, fromInner)
				o.name = toInner + suffix
			}
			outs = append(outs, o)
		}
		return outs, nil
	})
}

func (s *Service) writeTextArchive(ctx context.Context, vp zipArchivePath, content string) (TextFile, error) {
	data := []byte(content)
	if len(data) > MaxTextBytes {
		return TextFile{}, fmt.Errorf("%w: 超过 %d 字节", ErrTextTooLarge, MaxTextBytes)
	}
	if !isEditableText(data) {
		return TextFile{}, fmt.Errorf("%w: %s", ErrNotText, vp.display())
	}
	inner, err := normalizeInnerOrErr(vp)
	if err != nil {
		return TextFile{}, err
	}
	now := time.Now()
	err = s.rewriteZip(ctx, vp.archive, func(orig []zipOut) ([]zipOut, error) {
		for i, o := range orig {
			if o.name != inner {
				continue
			}
			if o.isDir {
				return nil, fmt.Errorf("%w: %s", ErrIsDirectory, vp.display())
			}
			hdr := o.src.FileHeader
			out := append([]zipOut{}, orig...)
			no := o
			no.src = nil
			no.rawName = ""
			no.header = &hdr
			no.hasData = true
			no.data = data
			no.modTime = now
			out[i] = no
			return out, nil
		}
		// 精确没找到：如果是目录（有子条目）回 ErrIsDirectory，否则不存在。
		if exists, isDir := zipNamesHas(orig, inner); exists {
			if isDir {
				return nil, fmt.Errorf("%w: %s", ErrIsDirectory, vp.display())
			}
		}
		return nil, fmt.Errorf("%w: %s", fs.ErrNotExist, vp.display())
	})
	if err != nil {
		return TextFile{}, err
	}
	return TextFile{Path: vp.display(), Size: int64(len(data)), MTime: now.Unix()}, nil
}

// deleteArchivePaths 删除一个压缩包内的一组路径（文件或整棵目录）。返回
// 被处理的顶层路径数。压缩包内删除无法进回收站，直接重写压缩包移除。
func (s *Service) deleteArchivePaths(ctx context.Context, archive string, vps []zipArchivePath) (int, error) {
	if len(vps) == 0 {
		return 0, nil
	}
	inners := make([]string, 0, len(vps))
	for _, vp := range vps {
		inner, err := normalizeInnerOrErr(vp)
		if err != nil {
			return 0, err
		}
		inners = append(inners, inner)
	}
	err := s.rewriteZip(ctx, archive, func(orig []zipOut) ([]zipOut, error) {
		for _, inner := range inners {
			if exists, _ := zipNamesHas(orig, inner); !exists {
				return nil, fmt.Errorf("%w: %s", fs.ErrNotExist, archive+"/"+inner)
			}
		}
		outs := make([]zipOut, 0, len(orig))
		for _, o := range orig {
			remove := false
			if o.name != "" {
				for _, inner := range inners {
					if o.name == inner || strings.HasPrefix(o.name, inner+"/") {
						remove = true
						break
					}
				}
			}
			if !remove {
				outs = append(outs, o)
			}
		}
		return outs, nil
	})
	if err != nil {
		return 0, err
	}
	return len(inners), nil
}

// ExtractResult 是解压缩的结果统计。
type ExtractResult struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Extract 把整个 ZIP 解压到 dstDir（必须已存在目录）。路径穿越条目一律
// 拒绝（先全量校验再写盘），已存在的同名文件默认报 ErrExists 不覆盖，
// 目录已存在可以继续合并。
func (s *Service) Extract(ctx context.Context, archivePath, dstDir string) (ExtractResult, error) {
	if err := ctx.Err(); err != nil {
		return ExtractResult{}, err
	}
	vp, ok, err := s.archivePathOf(archivePath)
	if err != nil {
		return ExtractResult{}, err
	}
	if !ok || vp.inner != "" {
		clean, cerr := cleanOnly(archivePath)
		if cerr != nil {
			return ExtractResult{}, cerr
		}
		if _, serr := os.Stat(clean); serr != nil {
			return ExtractResult{}, serr
		}
		return ExtractResult{}, fmt.Errorf("%w: %s 不是 ZIP 压缩包", ErrBadArchive, clean)
	}
	dstReal, err := AbsClean(dstDir)
	if err != nil {
		return ExtractResult{}, err
	}
	fiDst, err := os.Stat(dstReal)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ExtractResult{}, fmt.Errorf("%w: 解压目标目录 %s 不存在", ErrNotDirectory, dstReal)
		}
		return ExtractResult{}, err
	}
	if !fiDst.IsDir() {
		return ExtractResult{}, fmt.Errorf("%w: 解压目标 %s 不是目录", ErrNotDirectory, dstReal)
	}
	zrc, err := openZipFile(vp.archive)
	if err != nil {
		return ExtractResult{}, err
	}
	defer zrc.Close()

	type extractPlan struct {
		f      *zip.File
		name   string
		isDir  bool
		target string
		mode   fs.FileMode
		mod    time.Time
	}
	plans := make([]extractPlan, 0, len(zrc.File))
	seen := make(map[string]bool)
	for _, f := range zrc.File {
		if f.Mode()&fs.ModeSymlink != 0 {
			continue // 符号链接条目跳过，避免写出指向目的目录之外
		}
		name, isDir, ok := normalizeZipName(f.Name)
		if !ok {
			return ExtractResult{}, fmt.Errorf("%w: 压缩包内存在不安全路径 %q", ErrBadPath, f.Name)
		}
		if seen[name] {
			return ExtractResult{}, fmt.Errorf("%w: 压缩包内存在重复路径 %q", ErrExists, name)
		}
		target := filepath.Join(dstReal, filepath.FromSlash(name))
		rel, rerr := filepath.Rel(dstReal, target)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
			return ExtractResult{}, fmt.Errorf("%w: 压缩包内路径逃逸 %q", ErrBadPath, f.Name)
		}
		if fi, lerr := os.Lstat(target); lerr == nil {
			if !isDir || !fi.IsDir() {
				return ExtractResult{}, fmt.Errorf("%w: %s", ErrExists, target)
			}
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			return ExtractResult{}, lerr
		}
		seen[name] = true
		mode := f.Mode().Perm()
		if mode == 0 {
			if isDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		plans = append(plans, extractPlan{
			f: f, name: name, isDir: isDir, target: target, mode: mode,
			mod: zipEntryMTime(f, fiDst.ModTime()),
		})
	}
	var res ExtractResult
	for _, pl := range plans {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if pl.isDir {
			if err := os.MkdirAll(pl.target, pl.mode|0o700); err != nil {
				return res, fmt.Errorf("创建目录 %s 失败: %w", pl.target, err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(pl.target), 0o755); err != nil {
			return res, fmt.Errorf("创建目录失败: %w", err)
		}
		rc, err := pl.f.Open()
		if err != nil {
			return res, fmt.Errorf("%w: 打开条目 %q 失败: %v", ErrBadArchive, pl.name, err)
		}
		out, err := os.OpenFile(pl.target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			rc.Close()
			if errors.Is(err, fs.ErrExist) {
				return res, fmt.Errorf("%w: %s", ErrExists, pl.target)
			}
			return res, fmt.Errorf("创建 %s 失败: %w", pl.target, err)
		}
		buf := make([]byte, 1<<20)
		var written int64
		var copyErr error
		for {
			if err := ctx.Err(); err != nil {
				copyErr = err
				break
			}
			n, rerr := rc.Read(buf)
			if n > 0 {
				w, werr := out.Write(buf[:n])
				if werr != nil {
					copyErr = werr
					break
				}
				written += int64(w)
			}
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) {
					copyErr = rerr
				}
				break
			}
		}
		rc.Close()
		cerr := out.Close()
		if copyErr != nil || cerr != nil {
			_ = os.Remove(pl.target)
			if copyErr != nil {
				return res, fmt.Errorf("解压 %s 失败: %w", pl.name, copyErr)
			}
			return res, fmt.Errorf("解压 %s 失败: %w", pl.name, cerr)
		}
		_ = os.Chmod(pl.target, pl.mode)
		if !pl.mod.IsZero() {
			_ = os.Chtimes(pl.target, pl.mod, pl.mod)
		}
		res.Files++
		res.Bytes += written
	}
	return res, nil
}

// ---------- 跨路径/压缩包的复制与移动 ----------

func joinZipInner(dir, base string) string {
	dir = strings.Trim(dir, "/")
	base = strings.Trim(base, "/")
	if dir == "" {
		return base
	}
	if base == "" {
		return dir
	}
	return dir + "/" + base
}

// archiveInvolvement 解析源与目标，判断这次复制/移动是否涉及压缩包。
type archiveCopyContext struct {
	destIsArchive bool
	dest          zipArchivePath
	destReal      string
	srcs          []zipArchivePath // 与输入一一对应；非虚拟路径的 inner 为空
	srcVirtual    []bool
	handled       bool
}

func (s *Service) classifyArchiveOperation(srcs []string, dstDir string) (archiveCopyContext, error) {
	var c archiveCopyContext
	vpDst, okDst, err := s.archivePathOf(dstDir)
	if err != nil {
		return c, err
	}
	if okDst {
		if vpDst.inner != "" {
			c.destIsArchive = true
			c.dest = vpDst
		} else if fi, serr := os.Stat(vpDst.archive); serr == nil && fi.Mode().IsRegular() {
			// 目标是压缩包文件本身（例如在压缩包根目录里点粘贴），
			// 把整个压缩包根当作目标目录。
			c.destIsArchive = true
			c.dest = vpDst
		}
	}
	c.srcs = make([]zipArchivePath, len(srcs))
	c.srcVirtual = make([]bool, len(srcs))
	anyVirtual := false
	for i, p := range srcs {
		vp, ok, aerr := s.archivePathOf(p)
		if aerr != nil {
			return c, aerr
		}
		c.srcs[i] = vp
		if ok && vp.inner != "" {
			c.srcVirtual[i] = true
			anyVirtual = true
		}
	}
	if !anyVirtual && !c.destIsArchive {
		return c, nil
	}
	c.handled = true
	if !c.destIsArchive {
		realDst, err := s.resolveDstDir(dstDir)
		if err != nil {
			return c, err
		}
		c.destReal = realDst
	}
	return c, nil
}

// archiveSourceEntries 从源压缩包收集一个虚拟路径对应的条目。
type archiveSourceEntry struct {
	rel   string // 相对源根的前缀（文件为空串）
	f     *zip.File
	isDir bool
}

func collectArchiveSource(zrc *zip.ReadCloser, inner string) (isDir bool, entries []archiveSourceEntry, err error) {
	inner = strings.Trim(inner, "/")
	foundExactFile := false
	hasDesc := false
	for _, f := range zrc.File {
		name, d, ok := normalizeZipName(f.Name)
		if !ok {
			continue
		}
		if name == inner {
			if !d {
				foundExactFile = true
			}
			continue
		}
		if strings.HasPrefix(name, inner+"/") {
			hasDesc = true
		}
	}
	if !foundExactFile && !hasDesc {
		// 检查显式空目录条目。
		for _, f := range zrc.File {
			name, d, ok := normalizeZipName(f.Name)
			if ok && name == inner && d {
				return true, nil, nil
			}
		}
		return false, nil, fmt.Errorf("%w: %s", fs.ErrNotExist, inner)
	}
	if foundExactFile {
		for _, f := range zrc.File {
			name, d, ok := normalizeZipName(f.Name)
			if ok && name == inner && !d {
				if f.Mode()&fs.ModeSymlink != 0 {
					return false, nil, fmt.Errorf("%w: 压缩包内符号链接 %s", ErrNotRegular, inner)
				}
				return false, []archiveSourceEntry{{rel: "", f: f, isDir: false}}, nil
			}
		}
	}
	for _, f := range zrc.File {
		name, d, ok := normalizeZipName(f.Name)
		if !ok || !strings.HasPrefix(name, inner+"/") {
			continue
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		rel := strings.TrimPrefix(name, inner+"/")
		if rel == "" {
			continue
		}
		entries = append(entries, archiveSourceEntry{rel: rel, f: f, isDir: d || f.FileInfo().IsDir()})
	}
	return true, entries, nil
}

type archiveAddPlan struct {
	srcArchive string // 源压缩包（虚拟源用），用于生命周期管理
	root       string // 放进目标压缩包的根路径
	dir        bool
	srcInner   string
	entries    []archiveSourceEntry
	realPath   string
	realInfo   fs.FileInfo
}

func (s *Service) planArchiveCopySources(ctx context.Context, c archiveCopyContext, srcs []string) ([]archiveAddPlan, map[string]*zip.ReadCloser, int64, error) {
	readers := make(map[string]*zip.ReadCloser)
	closeAll := func() {
		for _, z := range readers {
			_ = z.Close()
		}
	}
	var plans []archiveAddPlan
	destInner := strings.Trim(c.dest.inner, "/")
	for i, p := range srcs {
		if err := ctx.Err(); err != nil {
			closeAll()
			return nil, nil, 0, err
		}
		vp := c.srcs[i]
		if c.srcVirtual[i] {
			inner, err := normalizeInnerOrErr(vp)
			if err != nil {
				closeAll()
				return nil, nil, 0, err
			}
			zrc := readers[vp.archive]
			if zrc == nil {
				zrc, err = openZipFile(vp.archive)
				if err != nil {
					closeAll()
					return nil, nil, 0, err
				}
				readers[vp.archive] = zrc
			}
			isDir, entries, err := collectArchiveSource(zrc, inner)
			if err != nil {
				closeAll()
				return nil, nil, 0, fmt.Errorf("%w: %s", err, vp.display())
			}
			if c.destIsArchive && vp.archive == c.dest.archive {
				// 同包内复制：不能把目录粘进它自己里面。
				root := joinZipInner(destInner, path.Base(inner))
				if root == inner {
					closeAll()
					return nil, nil, 0, fmt.Errorf("%w: 源与目标相同 (%s)", ErrBadPath, vp.display())
				}
				if strings.HasPrefix(root, inner+"/") {
					closeAll()
					return nil, nil, 0, fmt.Errorf("%w: 不能把 %s 复制到它自己之内", ErrBadPath, vp.display())
				}
			}
			plans = append(plans, archiveAddPlan{
				srcArchive: vp.archive, root: joinZipInner(destInner, path.Base(inner)),
				dir: isDir, srcInner: inner, entries: entries,
			})
			continue
		}
		// 真实文件系统源。
		realSrc, err := s.resolveSrcPath(p)
		if err != nil {
			closeAll()
			return nil, nil, 0, err
		}
		fi, err := os.Lstat(realSrc)
		if err != nil {
			closeAll()
			return nil, nil, 0, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			closeAll()
			return nil, nil, 0, fmt.Errorf("%w: %s 是符号链接", ErrNotRegular, p)
		}
		if !fi.IsDir() && !fi.Mode().IsRegular() {
			closeAll()
			return nil, nil, 0, fmt.Errorf("%w: %s", ErrUnsupportedFileType, p)
		}
		root := joinZipInner(destInner, filepath.Base(realSrc))
		plans = append(plans, archiveAddPlan{
			root: root, dir: fi.IsDir(), realPath: realSrc, realInfo: fi,
		})
	}
	return plans, readers, 0, nil
}

func zipOutsForPlan(ctx context.Context, pl archiveAddPlan) ([]zipOut, error) {
	var out []zipOut
	if pl.srcArchive != "" {
		if pl.dir {
			out = append(out, zipOut{name: pl.root, isDir: true, mode: fs.ModeDir | 0o755, modTime: time.Now()})
		}
		for _, e := range pl.entries {
			if e.isDir {
				out = append(out, zipOut{
					name: joinZipInner(pl.root, e.rel), isDir: true,
					mode: fs.ModeDir | 0o755, modTime: zipEntryMTime(e.f, time.Now()),
				})
				continue
			}
			out = append(out, zipOut{
				name: joinZipInner(pl.root, e.rel), src: e.f,
				modTime: zipEntryMTime(e.f, time.Now()),
			})
		}
		return out, nil
	}
	// 真实文件系统源。
	if !pl.dir {
		fi := pl.realInfo
		out = append(out, zipOut{
			name: pl.root, realPath: pl.realPath,
			mode: fi.Mode(), modTime: fi.ModTime(),
		})
		return out, nil
	}
	out = append(out, zipOut{name: pl.root, isDir: true, mode: fs.ModeDir | 0o755, modTime: pl.realInfo.ModTime()})
	err := filepath.WalkDir(pl.realPath, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == pl.realPath {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(pl.realPath, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil // 与 Zip 打包一致：跳过符号链接
		}
		if info.IsDir() {
			out = append(out, zipOut{
				name: joinZipInner(pl.root, rel), isDir: true,
				mode: info.Mode() | fs.ModeDir, modTime: info.ModTime(),
			})
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		out = append(out, zipOut{
			name: joinZipInner(pl.root, rel), realPath: p,
			mode: info.Mode(), modTime: info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// copyIntoArchive 处理涉及压缩包的复制。handled=false 表示与压缩包无关，
// 调用方继续走原有真实文件系统路径。
func (s *Service) copyIntoArchive(ctx context.Context, srcs []string, dstDir string, report progressFunc) (bool, int64, error) {
	c, err := s.classifyArchiveOperation(srcs, dstDir)
	if err != nil {
		return true, 0, err
	}
	if !c.handled {
		return false, 0, nil
	}
	if c.destIsArchive {
		done, err := s.copyIntoArchiveDest(ctx, c, srcs, report)
		return true, done, err
	}
	done, err := s.copyArchiveToReal(ctx, c, srcs, report)
	return true, done, err
}

func (s *Service) copyIntoArchiveDest(ctx context.Context, c archiveCopyContext, srcs []string, report progressFunc) (done int64, err error) {
	// 目标压缩包必须存在；目标内部目录必须是目录。
	plans, readers, _, err := s.planArchiveCopySources(ctx, c, srcs)
	if err != nil {
		return 0, err
	}
	defer func() {
		for _, z := range readers {
			_ = z.Close()
		}
	}()
	destInner := strings.Trim(c.dest.inner, "/")
	var plannedBytes int64
	err = s.rewriteZip(ctx, c.dest.archive, func(orig []zipOut) ([]zipOut, error) {
		if destInner != "" {
			exists, isDir := zipNamesHas(orig, destInner)
			if !exists {
				return nil, fmt.Errorf("%w: 目标压缩包目录 %s 不存在", ErrNotDirectory, destInner)
			}
			if !isDir {
				return nil, fmt.Errorf("%w: 目标 %s 不是目录", ErrNotDirectory, destInner)
			}
		}
		plannedRoots := map[string]bool{}
		var adds []zipOut
		for _, pl := range plans {
			if pl.root == "" {
				return nil, fmt.Errorf("%w: 目标路径为空", ErrBadPath)
			}
			if plannedRoots[pl.root] {
				return nil, fmt.Errorf("%w: 这一批里有两个条目都叫 %s", ErrExists, path.Base(pl.root))
			}
			plannedRoots[pl.root] = true
			if exists, _ := zipNamesHas(orig, pl.root); exists {
				return nil, fmt.Errorf("%w: %s", ErrExists, pl.root)
			}
			if zipAncestorIsFile(orig, pl.root) {
				return nil, fmt.Errorf("%w: 目标父路径是文件", ErrNotDirectory)
			}
			// 同一批中某个目标落在另一目标的子路径下也拒绝。
			for other := range plannedRoots {
				if other != pl.root && (strings.HasPrefix(pl.root, other+"/") || strings.HasPrefix(other, pl.root+"/")) {
					return nil, fmt.Errorf("%w: 目标路径冲突 %s", ErrExists, pl.root)
				}
			}
			items, perr := zipOutsForPlan(ctx, pl)
			if perr != nil {
				return nil, perr
			}
			if pl.srcArchive != "" {
				for _, e := range pl.entries {
					if !e.isDir {
						plannedBytes += int64(e.f.UncompressedSize64)
					}
				}
			} else if pl.realInfo != nil && !pl.dir {
				plannedBytes += pl.realInfo.Size()
			} else if pl.dir {
				filepath.WalkDir(pl.realPath, func(p string, d fs.DirEntry, werr error) error {
					if werr != nil || d == nil || d.IsDir() {
						return nil
					}
					if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() {
						plannedBytes += info.Size()
					}
					return nil
				})
			}
			adds = append(adds, items...)
		}
		return append(append([]zipOut{}, orig...), adds...), nil
	})
	if err != nil {
		return 0, err
	}
	if report != nil {
		if err := report(plannedBytes, len(plans)); err != nil {
			return 0, err
		}
	}
	return plannedBytes, nil
}

// copyArchiveToReal 把虚拟源解出到真实目录；同时存在真实源时交给原有复制路径。
func (s *Service) copyArchiveToReal(ctx context.Context, c archiveCopyContext, srcs []string, report progressFunc) (int64, error) {
	var realSrcs []string
	var totalBytes int64
	doneEntries := 0
	for i, p := range srcs {
		if err := ctx.Err(); err != nil {
			return totalBytes, err
		}
		if !c.srcVirtual[i] {
			realSrcs = append(realSrcs, p)
			continue
		}
		n, b, err := s.extractArchiveSourceToDir(ctx, c.srcs[i], c.destReal)
		if err != nil {
			return totalBytes, err
		}
		totalBytes += b
		doneEntries += n
		if report != nil {
			if err := report(totalBytes, doneEntries); err != nil {
				return totalBytes, err
			}
		}
	}
	if len(realSrcs) > 0 {
		base := totalBytes
		baseEntries := doneEntries
		got, err := s.copyInto(ctx, realSrcs, c.destReal, func(b int64, e int) error {
			if report != nil {
				return report(base+b, baseEntries+e)
			}
			return nil
		})
		totalBytes += got
		if err != nil {
			return totalBytes, err
		}
	}
	return totalBytes, nil
}

// extractArchiveSourceToDir 把一个虚拟文件/目录复制到真实目录 dstReal 下，
// 保留最底层名字（与“复制到目录里”语义一致）。
func (s *Service) extractArchiveSourceToDir(ctx context.Context, vp zipArchivePath, dstReal string) (int, int64, error) {
	inner, err := normalizeInnerOrErr(vp)
	if err != nil {
		return 0, 0, err
	}
	zrc, err := openZipFile(vp.archive)
	if err != nil {
		return 0, 0, err
	}
	defer zrc.Close()
	isDir, entries, err := collectArchiveSource(zrc, inner)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %s", err, vp.display())
	}
	root := filepath.Join(dstReal, path.Base(inner))
	if _, lerr := os.Lstat(root); lerr == nil {
		return 0, 0, fmt.Errorf("%w: %s", ErrExists, root)
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return 0, 0, lerr
	}
	if !isDir {
		f := entries[0].f
		if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
			return 0, 0, err
		}
		n, b, err := writeZipEntryToPath(ctx, f, root, filepath.Base(inner))
		if err != nil {
			return 0, 0, err
		}
		return n, b, nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return 0, 0, err
	}
	var files int
	var total int64
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return files, total, err
		}
		target := filepath.Join(root, filepath.FromSlash(e.rel))
		rel, rerr := filepath.Rel(root, target)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return files, total, fmt.Errorf("%w: 压缩包内路径逃逸 %q", ErrBadPath, e.f.Name)
		}
		if e.isDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return files, total, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return files, total, err
		}
		n, b, werr := writeZipEntryToPath(ctx, e.f, target, e.rel)
		if werr != nil {
			return files, total, werr
		}
		files += n
		total += b
	}
	return files, total, nil
}

func writeZipEntryToPath(ctx context.Context, f *zip.File, target, label string) (int, int64, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, 0, fmt.Errorf("%w: 打开条目 %q 失败: %v", ErrBadArchive, label, err)
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		rc.Close()
		if errors.Is(err, fs.ErrExist) {
			return 0, 0, fmt.Errorf("%w: %s", ErrExists, target)
		}
		return 0, 0, err
	}
	buf := make([]byte, 1<<20)
	var written int64
	var copyErr error
	for {
		if err := ctx.Err(); err != nil {
			copyErr = err
			break
		}
		n, rerr := rc.Read(buf)
		if n > 0 {
			w, werr := out.Write(buf[:n])
			if werr != nil {
				copyErr = werr
				break
			}
			written += int64(w)
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				copyErr = rerr
			}
			break
		}
	}
	rc.Close()
	cerr := out.Close()
	if copyErr != nil || cerr != nil {
		_ = os.Remove(target)
		if copyErr != nil {
			return 0, 0, fmt.Errorf("解压 %s 失败: %w", label, copyErr)
		}
		return 0, 0, cerr
	}
	mode := f.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	_ = os.Chmod(target, mode)
	if mod := f.Modified; !mod.IsZero() {
		_ = os.Chtimes(target, mod, mod)
	}
	return 1, written, nil
}

// moveManyArchive 处理涉及压缩包的移动：先完整复制（目标校验 + 写入），
// 成功后再删除源（压缩包内移除条目 / 真实文件 RemoveAll）。
func (s *Service) moveManyArchive(ctx context.Context, srcs []string, dstDir string, report progressFunc, resumed bool) (bool, int, error) {
	c, err := s.classifyArchiveOperation(srcs, dstDir)
	if err != nil {
		return true, 0, err
	}
	if !c.handled {
		return false, 0, nil
	}
	// 先复制。复制失败时源保持不动。
	if c.destIsArchive {
		if _, err := s.copyIntoArchiveDest(ctx, c, srcs, nil); err != nil {
			return true, 0, err
		}
	} else {
		if _, err := s.copyArchiveToReal(ctx, c, srcs, nil); err != nil {
			return true, 0, err
		}
	}
	// 复制成功后删除源。
	byArchive := make(map[string][]zipArchivePath)
	var realSources []string
	for i, p := range srcs {
		if c.srcVirtual[i] {
			byArchive[c.srcs[i].archive] = append(byArchive[c.srcs[i].archive], c.srcs[i])
		} else {
			realSources = append(realSources, p)
		}
	}
	// 同包移动时目标已经在包里；删除源只删原始路径（不会误删目标，
	// 因为计划阶段已拒绝目标落在源目录内部）。
	for archive, vps := range byArchive {
		if _, err := s.deleteArchivePaths(ctx, archive, vps); err != nil {
			return true, 0, err
		}
	}
	for _, p := range realSources {
		realSrc, rerr := s.resolveSrcPath(p)
		if rerr != nil {
			return true, 0, rerr
		}
		if rerr := os.RemoveAll(realSrc); rerr != nil {
			return true, 0, fmt.Errorf("移动后删除源 %s 失败: %w", realSrc, rerr)
		}
	}
	if report != nil {
		if err := report(0, len(srcs)); err != nil {
			return true, len(srcs), err
		}
	}
	return true, len(srcs), nil
}
