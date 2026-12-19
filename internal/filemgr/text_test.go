package filemgr

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTextReturnsUTF8Content(t *testing.T) {
	svc := NewService(Options{})
	dir := t.TempDir()
	p := filepath.Join(dir, "笔记.md")
	writeFile(t, p, "# 标题\n中文内容\n")

	tf, err := svc.ReadText(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if tf.Content != "# 标题\n中文内容\n" {
		t.Errorf("内容 = %q", tf.Content)
	}
	if tf.Size != int64(len(tf.Content)) {
		t.Errorf("Size=%d 与字节数不符", tf.Size)
	}
	if tf.MTime == 0 {
		t.Error("MTime 不应为 0")
	}
	if tf.Path == "" {
		t.Error("Path 不应为空")
	}
}

func TestReadTextEmptyFileIsValid(t *testing.T) {
	svc := NewService(Options{})
	p := filepath.Join(t.TempDir(), "empty.txt")
	writeFile(t, p, "")
	tf, err := svc.ReadText(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if tf.Content != "" || tf.Size != 0 {
		t.Errorf("空文件应返回空内容: %+v", tf)
	}
}

func TestReadTextRejectsDirectory(t *testing.T) {
	svc := NewService(Options{})
	dir := t.TempDir()
	_, err := svc.ReadText(context.Background(), dir)
	if !errors.Is(err, ErrIsDirectory) {
		t.Errorf("目录应返回 ErrIsDirectory, got %v", err)
	}
}

func TestReadTextMissingIsErrNotExist(t *testing.T) {
	svc := NewService(Options{})
	_, err := svc.ReadText(context.Background(), filepath.Join(t.TempDir(), "nope.txt"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("缺文件应保留 fs.ErrNotExist, got %v", err)
	}
}

func TestReadTextRejectsBinary(t *testing.T) {
	cases := map[string][]byte{
		"nul":      []byte("abc\x00def"),
		"png":      {0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d},
		"gbk":      {0xd6, 0xd0, 0xce, 0xc4, 0x0a},
		"bad utf8": {0xff, 0xfe, 0x41},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			svc := NewService(Options{})
			p := filepath.Join(t.TempDir(), "x.txt")
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := svc.ReadText(context.Background(), p)
			if !errors.Is(err, ErrNotText) {
				t.Errorf("应返回 ErrNotText, got %v", err)
			}
		})
	}
}

func TestReadTextRejectsTooLarge(t *testing.T) {
	svc := NewService(Options{})
	p := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(p, []byte(strings.Repeat("a", MaxTextBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := svc.ReadText(context.Background(), p)
	if !errors.Is(err, ErrTextTooLarge) {
		t.Errorf("应返回 ErrTextTooLarge, got %v", err)
	}
}

func TestWriteTextUpdatesContentAndKeepsMode(t *testing.T) {
	svc := NewService(Options{})
	dir := t.TempDir()
	p := filepath.Join(dir, "conf.toml")
	writeFile(t, p, "old")
	if err := os.Chmod(p, 0o640); err != nil {
		t.Fatal(err)
	}

	tf, err := svc.WriteText(context.Background(), p, "new 内容\n")
	if err != nil {
		t.Fatal(err)
	}
	if tf.Size != int64(len("new 内容\n")) {
		t.Errorf("Size=%d", tf.Size)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new 内容\n" {
		t.Errorf("盘上内容 = %q", got)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("权限应保持 0640, got %o", fi.Mode().Perm())
	}
	// 原子替换的临时文件不能留在目录里。
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".litepanel-save-") {
			t.Errorf("残留临时文件: %s", e.Name())
		}
	}
}

func TestWriteTextFollowsSymlink(t *testing.T) {
	svc := NewService(Options{})
	dir := t.TempDir()
	target := filepath.Join(dir, "real.txt")
	writeFile(t, target, "old")
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("平台不支持符号链接: %v", err)
	}
	if _, err := svc.WriteText(context.Background(), link, "new"); err != nil {
		t.Fatal(err)
	}
	// 链接本身还在，指向的文件被更新了。
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("符号链接应保留: %v %v", fi, err)
	}
	b, _ := os.ReadFile(target)
	if string(b) != "new" {
		t.Errorf("目标内容 = %q", b)
	}
}

func TestWriteTextRejectsMissingDirectoryAndBinary(t *testing.T) {
	svc := NewService(Options{})
	dir := t.TempDir()
	if _, err := svc.WriteText(context.Background(), filepath.Join(dir, "nope.txt"), "x"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("缺文件应返回 fs.ErrNotExist, got %v", err)
	}
	if _, err := svc.WriteText(context.Background(), dir, "x"); !errors.Is(err, ErrIsDirectory) {
		t.Errorf("目录应返回 ErrIsDirectory, got %v", err)
	}
	bad := filepath.Join(dir, "x.txt")
	writeFile(t, bad, "ok")
	if _, err := svc.WriteText(context.Background(), bad, "a\x00b"); !errors.Is(err, ErrNotText) {
		t.Errorf("NUL 内容应被拒: %v", err)
	}
	if _, err := svc.WriteText(context.Background(), bad, string([]byte{0xff, 0xfe})); !errors.Is(err, ErrNotText) {
		t.Errorf("非法 UTF-8 应被拒: %v", err)
	}
	if _, err := svc.WriteText(context.Background(), bad, strings.Repeat("a", MaxTextBytes+1)); !errors.Is(err, ErrTextTooLarge) {
		t.Errorf("超限内容应被拒: %v", err)
	}
}

func TestReadTextRejectsCanceledContext(t *testing.T) {
	svc := NewService(Options{})
	p := filepath.Join(t.TempDir(), "a.txt")
	writeFile(t, p, "x")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.ReadText(ctx, p); !errors.Is(err, context.Canceled) {
		t.Errorf("应为 context.Canceled, got %v", err)
	}
	if _, err := svc.WriteText(ctx, p, "y"); !errors.Is(err, context.Canceled) {
		t.Errorf("应为 context.Canceled, got %v", err)
	}
}
