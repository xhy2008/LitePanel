package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestFSDirSizeOK(t *testing.T) {
	h := setUpFiles(t)
	dir := filepath.Join(h.root, "资料 夹")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	res := h.get("/api/fs/dirsize?path=" + qs(dir))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("应 200, got %d", res.StatusCode)
	}
	var body struct {
		Size int64 `json:"size"`
	}
	decodeBody(t, res, &body)
	if body.Size < 3072 {
		t.Errorf("目录大小至少 3072, got %d", body.Size)
	}
}

func TestFSDirSizeErrors(t *testing.T) {
	h := setUpFiles(t)
	if res := h.get("/api/fs/dirsize"); res.StatusCode != http.StatusBadRequest {
		t.Errorf("缺 path 应 400, got %d", res.StatusCode)
	}
	f := filepath.Join(h.root, "file.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := h.get("/api/fs/dirsize?path=" + qs(f))
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("普通文件应 400 not_directory, got %d", res.StatusCode)
	}
	assertErrorCode(t, res, "not_directory")
	res = h.get("/api/fs/dirsize?path=" + qs(filepath.Join(h.root, "nope")))
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("不存在应 404, got %d", res.StatusCode)
	}
	assertErrorCode(t, res, "not_found")
}
