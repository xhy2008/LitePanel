package filemgr

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gabriel-vasile/mimetype"
)

// 压缩包（ZIP）内的虚拟文件系统。
//
// 压缩包被当成一个“像目录一样”的路径：/a/foo.zip 是压缩包根目录，
// /a/foo.zip/sub/file.txt 是包内路径。这样前端现有的面包屑、列表、预览、
// 重命名、剪切/复制/粘贴、删除等操作都可以直接复用，不需要另造一套界面。
//
// 读操作（列举/预览/下载/文本/缩略图）不把整个包解压到用户目录：
// 预览媒体会按需解出单个条目到面板自己的临时缓存目录（/tmp 内存盘），
// 其余直接流式读取 ZIP 条目。写操作（重命名/复制/移动/删除/新建目录/
// 文本保存/解压缩）全部通过“写临时文件 + 原子 rename”完成，避免把正在
// 修改的压缩包写坏。

// ErrBadArchive 表示压缩包损坏或不是受支持的压缩格式。API 映射 422。
var ErrBadArchive = errors.New("压缩包无法读取")

// zipArchivePath 是一个解析出来的压缩包虚拟路径。
type zipArchivePath struct {
	// archive 是磁盘上的压缩包路径（已解析符号链接）。
	archive string
	// inner 是包内路径（斜杠分隔、无首尾斜杠）；空串表示压缩包根目录。
	inner string
}

func (a zipArchivePath) display() string {
	if a.inner == "" {
		return a.archive
	}
	return a.archive + "/" + a.inner
}

// looksLikeZip 判断一个普通文件是否应作为 ZIP 压缩包对待。
// 先看扩展名再嗅探魔数：损坏的 .zip 也要走压缩包分支给出明确错误，
// 而不是被当成普通文件（点进去报“不是目录”）。
func looksLikeZip(p string, fi fs.FileInfo) bool {
	if !fi.Mode().IsRegular() {
		return false
	}
	if strings.EqualFold(filepath.Ext(p), ".zip") {
		return true
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [4]byte
	n, _ := io.ReadFull(f, head[:])
	if n < 4 {
		return false
	}
	return head[0] == 'P' && head[1] == 'K' &&
		((head[2] == 3 && head[3] == 4) || (head[2] == 5 && head[3] == 6) || (head[2] == 7 && head[3] == 8))
}

// archivePathOf 把一个路径解析成压缩包虚拟路径。
//
// 只从根往下找第一个“存在的普通文件”前缀：路径 /a/foo.zip/sub/file 中
// /a/foo.zip 是普通文件且像 ZIP，于是 archive=/a/foo.zip, inner=sub/file。
// /a/foo.zip 本身返回 inner=""（根），由调用方决定是把它当压缩包文件
// 还是压缩包根目录（List 当根目录，Open 当文件本身）。
//
// 普通目录、普通文件路径返回 ok=false，保持原来的文件系统语义。
func (s *Service) archivePathOf(p string) (zipArchivePath, bool, error) {
	clean, err := cleanOnly(p)
	if err != nil {
		return zipArchivePath{}, false, err
	}
	if clean == "/" {
		return zipArchivePath{}, false, nil
	}
	segs := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	cur := "/"
	for i, seg := range segs {
		cur = filepath.Join(cur, seg)
		fi, err := os.Stat(cur)
		if err != nil {
			// 前缀不存在或不可访问：不是压缩包路径，交回普通文件系统报错。
			return zipArchivePath{}, false, nil
		}
		if fi.IsDir() {
			continue
		}
		if !looksLikeZip(cur, fi) {
			return zipArchivePath{}, false, nil
		}
		resolved, rerr := filepath.EvalSymlinks(cur)
		if rerr != nil {
			resolved = cur
		}
		inner := strings.Join(segs[i+1:], "/")
		inner = strings.Trim(inner, "/")
		if inner != "" {
			ci := path.Clean(inner)
			if ci == "." || ci == ".." || strings.HasPrefix(ci, "../") {
				return zipArchivePath{}, false, fmt.Errorf("%w: 压缩包内路径 %q 不合法", ErrBadPath, p)
			}
			inner = ci
		}
		return zipArchivePath{archive: resolved, inner: inner}, true, nil
	}
	return zipArchivePath{}, false, nil
}

func openZipFile(p string) (*zip.ReadCloser, error) {
	zrc, err := zip.OpenReader(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrBadArchive, err)
	}
	return zrc, nil
}

// normalizeZipName 把 ZIP 条目原始名字规范成安全的包内斜杠路径。
// 返回 ok=false 表示路径不安全（绝对路径、.. 穿越、空名字）——这样的条目
// 在列举/解压时一律跳过，防止 zip slip。
func normalizeZipName(raw string) (name string, isDir bool, ok bool) {
	s := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasSuffix(s, "/") {
		isDir = true
	}
	s = strings.TrimSuffix(s, "/")
	if s == "" || strings.HasPrefix(s, "/") {
		return "", false, false
	}
	// Windows 盘符路径（C:/...）也属于绝对路径，拒绝。
	if len(s) >= 2 && s[1] == ':' {
		return "", false, false
	}
	clean := path.Clean(s)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false, false
	}
	if strings.HasPrefix(clean, "/") {
		return "", false, false
	}
	return clean, isDir, true
}

func zipEntryIsDir(f *zip.File) bool {
	return strings.HasSuffix(f.Name, "/") || f.FileInfo().IsDir()
}

func zipEntryMode(f *zip.File, isDir bool) fs.FileMode {
	m := f.Mode()
	if m == 0 {
		if isDir {
			return fs.ModeDir | 0o755
		}
		return 0o644
	}
	if isDir {
		return m | fs.ModeDir
	}
	return m
}

func zipEntryMTime(f *zip.File, archiveMod time.Time) time.Time {
	if !f.Modified.IsZero() {
		return f.Modified
	}
	return archiveMod
}

// zipEntryMIME 读取条目开头并识别类型（与列表/预览同一套内容识别口径）。
func zipEntryMIME(f *zip.File) string {
	rc, err := f.Open()
	if err != nil {
		return "application/octet-stream"
	}
	defer rc.Close()
	buf := make([]byte, 3072)
	n, _ := io.ReadFull(rc, buf)
	if n == 0 {
		// 空文件按文本处理，与 mimetype 对空内容的判断一致。
		return "text/plain; charset=utf-8"
	}
	return mimetype.Detect(buf[:n]).String()
}

func archiveDisplayName(a zipArchivePath, entry string) string {
	if entry == "" {
		return a.display()
	}
	return a.archive + "/" + entry
}

func (s *Service) listArchive(ctx context.Context, vp zipArchivePath, opts ListOptions) (ListPage, error) {
	if err := ctx.Err(); err != nil {
		return ListPage{}, err
	}
	fiArchive, err := os.Stat(vp.archive)
	if err != nil {
		return ListPage{}, err
	}
	zrc, err := openZipFile(vp.archive)
	if err != nil {
		return ListPage{}, err
	}
	defer zrc.Close()

	inner := strings.Trim(vp.inner, "/")
	// 确认目标路径存在且是目录：精确命中文件条目 -> 不是目录；
	// 精确目录条目或任何子条目 -> 目录；根目录永远存在。
	existsDir := inner == ""
	exactFile := false
	if inner != "" {
		for _, f := range zrc.File {
			name, isDir, ok := normalizeZipName(f.Name)
			if !ok || name != inner {
				continue
			}
			if isDir {
				existsDir = true
			} else {
				exactFile = true
			}
		}
		if !existsDir {
			for _, f := range zrc.File {
				name, _, ok := normalizeZipName(f.Name)
				if ok && strings.HasPrefix(name, inner+"/") {
					existsDir = true
					break
				}
			}
		}
	}
	if exactFile && !existsDir {
		return ListPage{}, fmt.Errorf("%w: %s", ErrNotDirectory, archiveDisplayName(vp, inner))
	}
	if !existsDir {
		return ListPage{}, fmt.Errorf("%w: %s", fs.ErrNotExist, archiveDisplayName(vp, inner))
	}

	type childInfo struct {
		row  row
		file *zip.File // 仅当这是显式文件条目
	}
	children := make(map[string]*childInfo)
	getChild := func(name string) *childInfo {
		c := children[name]
		if c == nil {
			mode := fs.ModeDir | 0o755
			c = &childInfo{row: row{name: name, key: foldKey(name), isDir: true, mode: mode}}
			children[name] = c
		}
		return c
	}
	for _, f := range zrc.File {
		name, isDir, ok := normalizeZipName(f.Name)
		if !ok {
			continue
		}
		if inner != "" {
			if name == inner {
				if isDir {
					c := getChild(path.Base(inner))
					c.row.size = int64(f.UncompressedSize64)
					c.row.mtime = zipEntryMTime(f, fiArchive.ModTime())
					c.row.mode = zipEntryMode(f, true)
				}
				continue
			}
			if !strings.HasPrefix(name, inner+"/") {
				continue
			}
			name = name[len(inner)+1:]
			if name == "" {
				continue
			}
		}
		parts := strings.Split(name, "/")
		child := parts[0]
		if child == "" {
			continue
		}
		if !opts.Hidden && strings.HasPrefix(child, ".") {
			continue
		}
		isChildDir := len(parts) > 1 || isDir
		c := getChild(child)
		if !isChildDir {
			c.row.isDir = false
			c.row.size = int64(f.UncompressedSize64)
			c.row.mtime = zipEntryMTime(f, fiArchive.ModTime())
			c.row.mode = zipEntryMode(f, false)
			c.row.mime = "" // 稍后按页识别
			c.file = f
			if opts.Sort == SortType {
				c.row.ext = extOf(child)
			}
		} else if len(parts) == 1 && isDir {
			// 显式目录条目：保留时间/权限（大小仍按目录惯例不展示）。
			c.row.isDir = true
			c.row.size = 0
			c.row.mtime = zipEntryMTime(f, fiArchive.ModTime())
			c.row.mode = zipEntryMode(f, true)
		} else if c.row.mtime.IsZero() {
			c.row.mtime = fiArchive.ModTime()
		}
	}
	rows := make([]row, 0, len(children))
	for _, c := range children {
		if c.row.isDir {
			c.row.size = 0
			c.row.mime = "inode/directory"
		} else if opts.Sort == SortType && c.row.ext == "" {
			c.row.ext = extOf(c.row.name)
		}
		rows = append(rows, c.row)
	}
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
	lo := (page - 1) * size
	if lo > total {
		lo = total
	}
	hi := lo + size
	if hi > total {
		hi = total
	}
	pageRows := rows[lo:hi]
	// 按页识别文件 MIME（与真实目录列表同样的代价边界）。
	for i := range pageRows {
		if pageRows[i].isDir {
			continue
		}
		if c := children[pageRows[i].name]; c != nil && c.file != nil {
			pageRows[i].mime = zipEntryMIME(c.file)
		} else {
			pageRows[i].mime = "application/octet-stream"
		}
	}
	entries := make([]Entry, 0, len(pageRows))
	for _, r := range pageRows {
		entries = append(entries, r.entry())
	}
	return ListPage{
		Path: archiveDisplayName(vp, inner), Page: page, Size: size, Total: total,
		Dirs: dirs, Files: files, Entries: entries, Archive: true,
	}, nil
}

func (s *Service) statArchiveEntry(ctx context.Context, vp zipArchivePath) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	fiArchive, err := os.Stat(vp.archive)
	if err != nil {
		return Entry{}, err
	}
	zrc, err := openZipFile(vp.archive)
	if err != nil {
		return Entry{}, err
	}
	defer zrc.Close()
	inner := strings.Trim(vp.inner, "/")
	if inner == "" {
		return Entry{}, fmt.Errorf("%w: 空路径", ErrBadPath)
	}
	var exact *zip.File
	var exactDir bool
	hasDesc := false
	for _, f := range zrc.File {
		name, isDir, ok := normalizeZipName(f.Name)
		if !ok {
			continue
		}
		if name == inner {
			exact = f
			exactDir = isDir
		}
		if strings.HasPrefix(name, inner+"/") {
			hasDesc = true
		}
	}
	if exact == nil && !hasDesc {
		return Entry{}, fmt.Errorf("%w: %s", fs.ErrNotExist, vp.display())
	}
	e := Entry{Name: path.Base(inner), Path: vp.display()}
	if exact != nil && !exactDir {
		e.IsDir = false
		e.Size = int64(exact.UncompressedSize64)
		e.MTime = zipEntryMTime(exact, fiArchive.ModTime()).Unix()
		e.Mode = zipEntryMode(exact, false).String()
		e.MIME = zipEntryMIME(exact)
		return e, nil
	}
	e.IsDir = true
	e.Mode = (fs.ModeDir | 0o755).String()
	e.MIME = "inode/directory"
	if exact != nil {
		e.MTime = zipEntryMTime(exact, fiArchive.ModTime()).Unix()
		e.Mode = zipEntryMode(exact, true).String()
	} else {
		e.MTime = fiArchive.ModTime().Unix()
	}
	return e, nil
}

// archiveCacheDir 是压缩包条目预览缓存目录（系统临时目录/内存盘下）。
func (s *Service) archiveCacheDir() string {
	if s.transcodeRoot != "" {
		return filepath.Join(filepath.Dir(s.transcodeRoot), "litepanel-archive")
	}
	return filepath.Join(os.TempDir(), "litepanel-archive")
}

// openArchiveEntry 把一个包内文件按需解到缓存文件，并返回可随机读的句柄。
// 这样图片/视频/音频/文本/下载/转码整套现有管线都能直接复用。
func (s *Service) openArchiveEntry(ctx context.Context, vp zipArchivePath) (Opened, error) {
	if err := ctx.Err(); err != nil {
		return Opened{}, err
	}
	fiArchive, err := os.Stat(vp.archive)
	if err != nil {
		return Opened{}, err
	}
	zrc, err := openZipFile(vp.archive)
	if err != nil {
		return Opened{}, err
	}
	defer zrc.Close()
	inner := strings.Trim(vp.inner, "/")
	var target *zip.File
	var isDir bool
	for _, f := range zrc.File {
		name, dir, ok := normalizeZipName(f.Name)
		if !ok || name != inner {
			continue
		}
		target = f
		isDir = dir
		break
	}
	if target == nil {
		// 可能是隐式目录或不存在。
		for _, f := range zrc.File {
			name, _, ok := normalizeZipName(f.Name)
			if ok && strings.HasPrefix(name, inner+"/") {
				return Opened{}, fmt.Errorf("%w: %s", ErrIsDirectory, vp.display())
			}
		}
		return Opened{}, fmt.Errorf("%w: %s", fs.ErrNotExist, vp.display())
	}
	if isDir || target.FileInfo().IsDir() {
		return Opened{}, fmt.Errorf("%w: %s", ErrIsDirectory, vp.display())
	}
	if target.Mode()&fs.ModeSymlink != 0 {
		return Opened{}, fmt.Errorf("%w: %s", ErrNotRegular, vp.display())
	}

	mod := zipEntryMTime(target, fiArchive.ModTime())
	keyRaw := fmt.Sprintf("%s|%d|%d|%s|%d|%d|%d", vp.archive, fiArchive.Size(), fiArchive.ModTime().UnixNano(),
		inner, target.CRC32, target.UncompressedSize64, mod.UnixNano())
	sum := sha256.Sum256([]byte(keyRaw))
	dir := s.archiveCacheDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Opened{}, fmt.Errorf("创建压缩包预览缓存失败: %w", err)
	}
	finalPath := filepath.Join(dir, hex.EncodeToString(sum[:]))
	if _, err := os.Stat(finalPath); err != nil {
		rc, err := target.Open()
		if err != nil {
			return Opened{}, fmt.Errorf("%w: 打开条目失败: %v", ErrBadArchive, err)
		}
		tmp, err := os.CreateTemp(dir, ".entry-*")
		if err != nil {
			rc.Close()
			return Opened{}, fmt.Errorf("创建压缩包预览缓存失败: %w", err)
		}
		tmpName := tmp.Name()
		cleanup := func() {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
		buf := make([]byte, 1<<20)
		for {
			if err := ctx.Err(); err != nil {
				rc.Close()
				cleanup()
				return Opened{}, err
			}
			n, rerr := rc.Read(buf)
			if n > 0 {
				if _, werr := tmp.Write(buf[:n]); werr != nil {
					rc.Close()
					cleanup()
					return Opened{}, fmt.Errorf("写压缩包预览缓存失败: %w", werr)
				}
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					break
				}
				rc.Close()
				cleanup()
				return Opened{}, fmt.Errorf("%w: 读取条目失败: %v", ErrBadArchive, rerr)
			}
		}
		rc.Close()
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return Opened{}, err
		}
		if !mod.IsZero() {
			_ = os.Chtimes(tmpName, mod, mod)
		}
		if err := os.Rename(tmpName, finalPath); err != nil {
			_ = os.Remove(tmpName)
			return Opened{}, err
		}
		s.pruneArchiveCache(dir, finalPath)
	}
	f, err := os.Open(finalPath)
	if err != nil {
		return Opened{}, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return Opened{}, err
	}
	m, err := mimetype.DetectReader(f)
	if err != nil {
		f.Close()
		return Opened{}, fmt.Errorf("识别文件类型失败 (%v): %w", vp.display(), err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return Opened{}, fmt.Errorf("重置读取位置失败 (%v): %w", vp.display(), err)
	}
	return Opened{
		File: f, Name: path.Base(inner), Path: finalPath,
		Size: fi.Size(), ModTime: mod, MIME: m.String(),
	}, nil
}

// pruneArchiveCache 限制压缩包预览缓存大小（与转码缓存相同的取舍）。
func (s *Service) pruneArchiveCache(dir, keep string) {
	const (
		maxAge   = 7 * 24 * time.Hour
		maxBytes = int64(1 << 30)
	)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	items := make([]item, 0, len(entries))
	var total int64
	now := time.Now()
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if now.Sub(info.ModTime()) > maxAge && p != keep {
			_ = os.Remove(p)
			continue
		}
		items = append(items, item{p, info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= maxBytes {
		return
	}
	// 从最旧开始删到上限以内。
	for total > maxBytes && len(items) > 0 {
		old := 0
		for i := 1; i < len(items); i++ {
			if items[i].mod.Before(items[old].mod) {
				old = i
			}
		}
		it := items[old]
		if it.path != keep {
			if err := os.Remove(it.path); err == nil {
				total -= it.size
			}
		}
		items = append(items[:old], items[old+1:]...)
	}
}

func (s *Service) readTextArchive(ctx context.Context, vp zipArchivePath) (TextFile, error) {
	op, err := s.openArchiveEntry(ctx, vp)
	if err != nil {
		return TextFile{}, err
	}
	defer op.File.Close()
	if op.Size > MaxTextBytes {
		return TextFile{}, fmt.Errorf("%w: %d 字节", ErrTextTooLarge, op.Size)
	}
	data, err := io.ReadAll(io.LimitReader(op.File, MaxTextBytes+1))
	if err != nil {
		return TextFile{}, fmt.Errorf("读取 %s 失败: %w", vp.display(), err)
	}
	if len(data) > MaxTextBytes {
		return TextFile{}, fmt.Errorf("%w: 超过 %d 字节", ErrTextTooLarge, MaxTextBytes)
	}
	if !isEditableText(data) {
		return TextFile{}, fmt.Errorf("%w: %s", ErrNotText, vp.display())
	}
	return TextFile{
		Path: vp.display(), Content: string(data), Size: int64(len(data)), MTime: op.ModTime.Unix(),
	}, nil
}

func (s *Service) dirSizeArchive(ctx context.Context, vp zipArchivePath) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	zrc, err := openZipFile(vp.archive)
	if err != nil {
		return 0, err
	}
	defer zrc.Close()
	inner := strings.Trim(vp.inner, "/")
	if inner == "" {
		var sum int64
		for _, f := range zrc.File {
			_, isDir, ok := normalizeZipName(f.Name)
			if ok && !isDir && !f.FileInfo().IsDir() {
				sum += int64(f.UncompressedSize64)
			}
		}
		return sum, nil
	}
	foundDir := false
	for _, f := range zrc.File {
		name, isDir, ok := normalizeZipName(f.Name)
		if !ok {
			continue
		}
		if name == inner && !isDir {
			return 0, fmt.Errorf("%w: %s", ErrNotDirectory, vp.display())
		}
		if name == inner && isDir {
			foundDir = true
		}
		if strings.HasPrefix(name, inner+"/") {
			foundDir = true
		}
	}
	if !foundDir {
		return 0, fmt.Errorf("%w: %s", fs.ErrNotExist, vp.display())
	}
	var sum int64
	for _, f := range zrc.File {
		name, isDir, ok := normalizeZipName(f.Name)
		if !ok || isDir || f.FileInfo().IsDir() {
			continue
		}
		if strings.HasPrefix(name, inner+"/") {
			sum += int64(f.UncompressedSize64)
		}
	}
	return sum, nil
}
