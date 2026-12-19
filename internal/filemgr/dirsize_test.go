package filemgr

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDirSizeCountsFilesRecursively(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{})
	n, err := svc.DirSize(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	// GNU du 的 apparent size 可能把目录项自身也算进去，uutils 只算文件；
	// 断言至少覆盖文件内容且没有离谱到按块大小翻倍。
	if n < 3072 {
		t.Errorf("目录大小应至少含两个文件 3072 字节, got %d", n)
	}
	if n > 1<<20 {
		t.Errorf("目录大小异常偏大（是不是把块大小当字节了？）: %d", n)
	}
}

func TestDirSizeErrors(t *testing.T) {
	svc := NewService(Options{})
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DirSize(context.Background(), file); !errors.Is(err, ErrNotDirectory) {
		t.Errorf("普通文件应 ErrNotDirectory, got %v", err)
	}
	if _, err := svc.DirSize(context.Background(), filepath.Join(dir, "nope")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("不存在路径应 fs.ErrNotExist, got %v", err)
	}
	if _, err := svc.DirSize(context.Background(), "relative"); !errors.Is(err, ErrBadPath) {
		t.Errorf("相对路径应 ErrBadPath, got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.DirSize(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("已取消 ctx 应 context.Canceled, got %v", err)
	}
}
