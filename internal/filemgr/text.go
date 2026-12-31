package filemgr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// 文本文件的在线查看与简单编辑（文件管理器预览/编辑）。
//
// 只接受 UTF-8 且不含 NUL 字节的文件：编辑器按 UTF-8 读写，把一份 GBK/Big5
// 或二进制文件原样塞进输入框再保存，等于把用户的文件从里到外改写一遍 ——
// 而屏幕上看起来"只是改了一行"。宁可明确拒绝并说要下载处理。

// MaxTextBytes 是允许在线查看/编辑的文本文件大小上限。
//
// 2 MiB 是"能正常打开、不会把手机浏览器拖死"的折中：CodeMirror 对几 MB 的
// 纯文本仍然流畅，再大就会在手机上卡输入；而日志等超大文件用户多半是
// 搜关键字或下载，不是通篇编辑。
const MaxTextBytes = 2 << 20

// ErrTextTooLarge 表示文件超过 MaxTextBytes。API 映射 413。
var ErrTextTooLarge = errors.New("文件太大，无法在线查看/编辑")

// ErrNotText 表示内容不是可安全编辑的 UTF-8 文本。API 映射 415。
var ErrNotText = errors.New("不是可编辑的文本文件（仅支持 UTF-8）")

// TextFile 是文本查看/编辑接口的返回体。字段与前端一一对照。
type TextFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Size    int64  `json:"size"`
	MTime   int64  `json:"mtime"`
}

// isEditableText 用 mimetype 判定内容是否为可安全编辑的 UTF-8 文本。
//
// mimetype 按内容魔数/字节特征给出完整 MIME 层级：二进制是
// application/octet-stream（或图片/音视频等已知类型），文本都在
// text/plain 之下（text/html、application/json、text/markdown…）。
// 文本类还会带 charset 参数（由内容推断）；非 UTF-8 的文本（GBK/
// ISO-8859-1 等）在这里拒绝 —— 编辑器按 UTF-8 原样回写会把文件改坏。
func isEditableText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	m := mimetype.Detect(data)
	isText := false
	for cur := m; cur != nil; cur = cur.Parent() {
		if cur.Is("text/plain") {
			isText = true
			break
		}
	}
	if !isText {
		return false
	}
	mediaType, params, err := mime.ParseMediaType(m.String())
	if err != nil {
		return false
	}
	// text/* 必须能确证是 UTF-8：mimetype 对无法判定的内容会省掉 charset
	// 参数，这时不能当作 UTF-8 处理（保存会改坏文件）。
	if strings.HasPrefix(mediaType, "text/") && !strings.EqualFold(params["charset"], "utf-8") {
		return false
	}
	return true
}

// ReadText 读取一个文本文件供在线查看/编辑。
func (s *Service) ReadText(ctx context.Context, p string) (TextFile, error) {
	if err := ctx.Err(); err != nil {
		return TextFile{}, err
	}
	if vp, ok, aerr := s.archivePathOf(p); aerr != nil {
		return TextFile{}, aerr
	} else if ok && vp.inner != "" {
		return s.readTextArchive(ctx, vp)
	}
	full, err := AbsClean(p)
	if err != nil {
		return TextFile{}, err
	}
	pre, err := os.Stat(full)
	if err != nil {
		return TextFile{}, fmt.Errorf("打开失败 (%v): %w", p, err)
	}
	if pre.IsDir() {
		return TextFile{}, fmt.Errorf("%w: %s", ErrIsDirectory, full)
	}
	if !pre.Mode().IsRegular() {
		return TextFile{}, fmt.Errorf("%w: %s", ErrNotRegular, full)
	}
	f, err := os.Open(full)
	if err != nil {
		return TextFile{}, fmt.Errorf("打开失败 (%v): %w", p, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return TextFile{}, fmt.Errorf("读取信息失败 (%v): %w", p, err)
	}
	if fi.IsDir() {
		return TextFile{}, fmt.Errorf("%w: %s", ErrIsDirectory, full)
	}
	if !fi.Mode().IsRegular() {
		return TextFile{}, fmt.Errorf("%w: %s", ErrNotRegular, full)
	}
	if fi.Size() > MaxTextBytes {
		return TextFile{}, fmt.Errorf("%w: %d 字节", ErrTextTooLarge, fi.Size())
	}
	// 多读 1 字节：文件在 stat 之后被追加时也要发现超限，而不是悄悄截断。
	data, err := io.ReadAll(io.LimitReader(f, MaxTextBytes+1))
	if err != nil {
		return TextFile{}, fmt.Errorf("读取 %s 失败: %w", p, err)
	}
	if len(data) > MaxTextBytes {
		return TextFile{}, fmt.Errorf("%w: 超过 %d 字节", ErrTextTooLarge, MaxTextBytes)
	}
	if !isEditableText(data) {
		return TextFile{}, fmt.Errorf("%w: %s", ErrNotText, p)
	}
	return TextFile{
		Path:    full,
		Content: string(data),
		Size:    int64(len(data)),
		MTime:   fi.ModTime().Unix(),
	}, nil
}

// WriteText 覆盖写入一个已存在的文本文件。
//
// 用同目录临时文件 + rename 做原子替换：编辑器保存的是整份内容，直接
// O_TRUNC 写在写到一半时断电/崩溃会把原文件截成半截。同目录临时文件保证
// 与目标同一文件系统（rename 原子且不跨盘复制），先 chmod 成原文件权限再
// 改名，避免"保存一次就变成 0600"这种悄悄改权限的副作用。
func (s *Service) WriteText(ctx context.Context, p, content string) (TextFile, error) {
	if err := ctx.Err(); err != nil {
		return TextFile{}, err
	}
	if vp, ok, aerr := s.archivePathOf(p); aerr != nil {
		return TextFile{}, aerr
	} else if ok && vp.inner != "" {
		return s.writeTextArchive(ctx, vp, content)
	}
	data := []byte(content)
	if len(data) > MaxTextBytes {
		return TextFile{}, fmt.Errorf("%w: 超过 %d 字节", ErrTextTooLarge, MaxTextBytes)
	}
	if !isEditableText(data) {
		return TextFile{}, fmt.Errorf("%w: %s", ErrNotText, p)
	}
	full, err := AbsClean(p)
	if err != nil {
		return TextFile{}, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return TextFile{}, err // fs.ErrNotExist → 404；fs.ErrPermission → 403
	}
	if fi.IsDir() {
		return TextFile{}, fmt.Errorf("%w: %s", ErrIsDirectory, full)
	}

	tmp, err := os.CreateTemp(filepath.Dir(full), ".litepanel-save-*")
	if err != nil {
		return TextFile{}, fmt.Errorf("保存 %s 失败: %w", p, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return TextFile{}, fmt.Errorf("保存 %s 失败: %w", p, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return TextFile{}, fmt.Errorf("保存 %s 失败: %w", p, err)
	}
	if err := os.Chmod(tmpName, fi.Mode().Perm()); err != nil {
		cleanup()
		return TextFile{}, fmt.Errorf("保存 %s 失败: %w", p, err)
	}
	if err := os.Rename(tmpName, full); err != nil {
		cleanup()
		return TextFile{}, fmt.Errorf("保存 %s 失败: %w", p, err)
	}
	var mtime int64
	if after, err := os.Stat(full); err == nil {
		mtime = after.ModTime().Unix()
	}
	return TextFile{
		Path:  full,
		Size:  int64(len(data)),
		MTime: mtime,
	}, nil
}
