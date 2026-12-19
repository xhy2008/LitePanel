package api_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestPNG(t *testing.T, p string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 60))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFSThumbServesThumbnail(t *testing.T) {
	h := setUpFiles(t)
	p := filepath.Join(h.root, "pic.png")
	writeTestPNG(t, p)

	res := h.req("GET", "/api/fs/thumb?path="+qs(p), "", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("状态 %d: %s", res.StatusCode, drain(t, res))
	}
	if ct := res.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := res.Header.Get("Cache-Control"); !strings.Contains(cc, "max-age=") {
		t.Errorf("缺缓存头: %q", cc)
	}
	body := drain(t, res)
	if _, _, err := image.DecodeConfig(bytes.NewReader([]byte(body))); err != nil {
		t.Errorf("响应体不是图片: %v", err)
	}
}

func TestFSThumbNoThumbAndErrors(t *testing.T) {
	h := setUpFiles(t)
	txt := filepath.Join(h.root, "a.txt")
	writeFile(t, txt, "hello")

	res := h.req("GET", "/api/fs/thumb?path="+qs(txt), "", nil)
	if res.StatusCode != http.StatusNotFound || !strings.Contains(drain(t, res), `"code":"no_thumbnail"`) {
		t.Errorf("文本应 404 no_thumbnail, got %d", res.StatusCode)
	}
	res = h.req("GET", "/api/fs/thumb?path="+qs(filepath.Join(h.root, "nope.png")), "", nil)
	if res.StatusCode != http.StatusNotFound || !strings.Contains(drain(t, res), `"code":"not_found"`) {
		t.Errorf("缺文件应 404 not_found, got %d", res.StatusCode)
	}
	res = h.req("GET", "/api/fs/thumb", "", nil)
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("缺 path 应 400, got %d", res.StatusCode)
	}
	res = h.req("GET", "/api/fs/thumb?path="+qs(h.root), "", nil)
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("目录应 400, got %d", res.StatusCode)
	}
}

func TestFSThumbRequiresFiles(t *testing.T) {
	h := newHarness(t)
	res := h.do("GET", "/api/fs/thumb?path=/a", "", "")
	if res.StatusCode != http.StatusNotImplemented {
		t.Errorf("未接文件模块应 501, got %d", res.StatusCode)
	}
}
