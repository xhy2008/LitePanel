package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litepanel/internal/filemgr"
)

func drain(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func decodeTextResp(t *testing.T, res *http.Response) map[string]any {
	t.Helper()
	var m map[string]any
	decodeBody(t, res, &m)
	return m
}

func (f *filesHarness) req(method, path, body string, headers map[string]string) *http.Response {
	f.t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w.Result()
}

func TestFSRawServesInlineWithRange(t *testing.T) {
	h := setUpFiles(t)
	p := filepath.Join(h.root, "照片.png")
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	if err := os.WriteFile(p, png, 0o644); err != nil {
		t.Fatal(err)
	}

	res := h.req("GET", "/api/fs/raw?path="+qs(p), "", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("状态 %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q", ct)
	}
	cd := res.Header.Get("Content-Disposition")
	if !strings.HasPrefix(cd, "inline;") {
		t.Errorf("应 inline, got %q", cd)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("缺 nosniff")
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Error("缺 CSP sandbox")
	}
	if got := drain(t, res); got != string(png) {
		t.Errorf("body = %q", got)
	}

	// Range：视频拖动进度条依赖 206。
	res2 := h.req("GET", "/api/fs/raw?path="+qs(p), "", map[string]string{"Range": "bytes=2-5"})
	if res2.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range 应 206, got %d", res2.StatusCode)
	}
	if got := drain(t, res2); got != string(png[2:6]) {
		t.Errorf("Range body = %q", got)
	}
}

func TestFSRawRejectsDirectoryAndMissing(t *testing.T) {
	h := setUpFiles(t)
	if res := h.req("GET", "/api/fs/raw?path="+qs(h.root), "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("目录应 400, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/raw?path="+qs(filepath.Join(h.root, "nope.bin")), "", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("缺文件应 404, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/raw", "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("缺 path 应 400, got %d", res.StatusCode)
	}
}

func TestFSTextReadReturnsContent(t *testing.T) {
	h := setUpFiles(t)
	p := filepath.Join(h.root, "笔记.txt")
	writeFile(t, p, "第一行\n第二行\n")

	res := h.req("GET", "/api/fs/text?path="+qs(p), "", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("状态 %d", res.StatusCode)
	}
	m := decodeTextResp(t, res)
	if m["content"] != "第一行\n第二行\n" {
		t.Errorf("content = %v", m["content"])
	}
	if m["size"].(float64) != float64(len("第一行\n第二行\n")) {
		t.Errorf("size = %v", m["size"])
	}
	if m["mtime"].(float64) == 0 {
		t.Error("mtime 不为 0")
	}
}

func TestFSTextReadErrors(t *testing.T) {
	h := setUpFiles(t)
	bin := filepath.Join(h.root, "a.bin")
	writeFile(t, bin, string([]byte{0x00, 0x01, 0xff}))
	res := h.req("GET", "/api/fs/text?path="+qs(bin), "", nil)
	if res.StatusCode != http.StatusUnsupportedMediaType || !strings.Contains(drain(t, res), `"code":"not_text"`) {
		t.Errorf("二进制应 415 not_text, got %d", res.StatusCode)
	}

	big := filepath.Join(h.root, "big.txt")
	if err := os.WriteFile(big, []byte(strings.Repeat("a", filemgr.MaxTextBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	res = h.req("GET", "/api/fs/text?path="+qs(big), "", nil)
	if res.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(drain(t, res), `"code":"too_large"`) {
		t.Errorf("超限应 413 too_large, got %d", res.StatusCode)
	}

	if res := h.req("GET", "/api/fs/text?path="+qs(filepath.Join(h.root, "nope.txt")), "", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("缺文件应 404, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/text", "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("缺 path 应 400, got %d", res.StatusCode)
	}
}

func TestFSTextWriteSavesContent(t *testing.T) {
	h := setUpFiles(t)
	p := filepath.Join(h.root, "a.txt")
	writeFile(t, p, "old")

	res := h.req("PUT", "/api/fs/text", `{"path":`+jq(p)+`,"content":"new\n内容"}`, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("状态 %d: %s", res.StatusCode, drain(t, res))
	}
	m := decodeTextResp(t, res)
	if m["size"].(float64) != float64(len("new\n内容")) {
		t.Errorf("size = %v", m["size"])
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "new\n内容" {
		t.Errorf("盘上内容 = %q", b)
	}
}

func TestFSTextWriteErrors(t *testing.T) {
	h := setUpFiles(t)
	p := filepath.Join(h.root, "a.txt")
	writeFile(t, p, "ok")

	cases := []struct {
		name, body string
		status     int
		code       string
	}{
		{"非法 JSON", `{`, http.StatusBadRequest, "bad_request"},
		{"未知字段", `{"path":"` + p + `","content":"x","extra":1}`, http.StatusBadRequest, "bad_request"},
		{"缺 path", `{"content":"x"}`, http.StatusBadRequest, "bad_path"},
		{"目录", `{"path":` + jq(h.root) + `,"content":"x"}`, http.StatusBadRequest, "is_directory"},
		{"NUL 内容", `{"path":` + jq(p) + `,"content":"a\u0000b"}`, http.StatusUnsupportedMediaType, "not_text"},
		{"超限内容", `{"path":` + jq(p) + `,"content":"` + strings.Repeat("a", filemgr.MaxTextBytes+1) + `"}`, http.StatusRequestEntityTooLarge, "too_large"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := h.req("PUT", "/api/fs/text", c.body, nil)
			if res.StatusCode != c.status {
				t.Fatalf("状态应为 %d, got %d: %s", c.status, res.StatusCode, drain(t, res))
			}
			if !strings.Contains(drain(t, res), `"code":"`+c.code+`"`) {
				t.Errorf("错误 code 应为 %s", c.code)
			}
		})
	}
}

// 文件模块没接时 /fs/raw 与 /fs/text 也要 501（与其它文件接口一致）。
func TestFSPreviewRequiresFiles(t *testing.T) {
	h := newHarness(t)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/fs/raw?path=/a", ""},
		{"GET", "/api/fs/play?path=/a", ""},
		{"GET", "/api/fs/hls/playlist?path=/a", ""},
		{"GET", "/api/fs/hls/segment?path=/a&index=0", ""},
		{"GET", "/api/fs/text?path=/a", ""},
		{"PUT", "/api/fs/text", `{"path":"/a","content":"x"}`},
	} {
		res := h.do(c.method, c.path, c.body, "")
		if res.StatusCode != http.StatusNotImplemented {
			t.Errorf("%s %s 应 501, got %d", c.method, c.path, res.StatusCode)
		}
	}
}
