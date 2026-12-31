package api_test

import (
	"archive/zip"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestZip(t *testing.T, p string, files map[string]string) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFSArchiveBrowsePreviewAndEdit(t *testing.T) {
	h := setUpFiles(t)
	zp := filepath.Join(h.root, "demo.zip")
	writeTestZip(t, zp, map[string]string{
		"docs/guide.txt": "guide",
		"readme.txt":     "hello",
	})

	// 列表：进入压缩包根目录，像目录一样带 archive 标记。
	res := h.get("/api/fs/list?path=" + qs(zp) + "&page=1&size=500")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list status %d: %s", res.StatusCode, drain(t, res))
	}
	var page map[string]any
	decodeBodyRaw(t, res, &page)
	if page["archive"] != true {
		t.Errorf("archive 标记缺失: %v", page)
	}
	entries := page["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("根条目数 = %d", len(entries))
	}

	// 包内文本预览与保存。
	res = h.get("/api/fs/text?path=" + qs(zp+"/readme.txt"))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("text status %d", res.StatusCode)
	}
	var tf map[string]any
	decodeBodyRaw(t, res, &tf)
	if tf["content"] != "hello" || tf["path"] != zp+"/readme.txt" {
		t.Errorf("text = %v", tf)
	}
	res = h.req("PUT", "/api/fs/text", `{"path":`+jq(zp+"/readme.txt")+`,"content":"changed"}`, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("write status %d: %s", res.StatusCode, drain(t, res))
	}
	res = h.get("/api/fs/text?path=" + qs(zp+"/readme.txt"))
	decodeBodyRaw(t, res, &tf)
	if tf["content"] != "changed" {
		t.Errorf("保存后 content = %v", tf["content"])
	}

	// 原始字节预览（图片/视频线路）走同一套 Open。
	res = h.get("/api/fs/raw?path=" + qs(zp+"/docs/guide.txt"))
	if res.StatusCode != http.StatusOK || drain(t, res) != "guide" {
		t.Errorf("raw status %d", res.StatusCode)
	}

	// 重命名包内文件。
	res = h.post("/api/fs/rename", `{"from":`+jq(zp+"/readme.txt")+`,"to":`+jq(zp+"/README.md")+`}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("rename status %d: %s", res.StatusCode, drain(t, res))
	}
	res = h.get("/api/fs/list?path=" + qs(zp) + "&page=1&size=500")
	decodeBodyRaw(t, res, &page)
	found := false
	for _, it := range page["entries"].([]any) {
		if it.(map[string]any)["name"] == "README.md" {
			found = true
		}
	}
	if !found {
		t.Error("重命名后列表里没有 README.md")
	}
}

func TestFSArchiveExtractAPI(t *testing.T) {
	h := setUpFiles(t)
	zp := filepath.Join(h.root, "pack.zip")
	writeTestZip(t, zp, map[string]string{
		"dir/a.txt": "aaa",
		"b.txt":     "bb",
	})
	out := filepath.Join(h.root, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	res := h.post("/api/fs/extract", `{"path":`+jq(zp)+`,"dst":`+jq(out)+`}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("extract status %d: %s", res.StatusCode, drain(t, res))
	}
	var got map[string]any
	decodeBodyRaw(t, res, &got)
	if got["files"].(float64) != 2 || got["bytes"].(float64) != 5 {
		t.Errorf("extract 响应 = %v", got)
	}
	if b, err := os.ReadFile(filepath.Join(out, "dir", "a.txt")); err != nil || string(b) != "aaa" {
		t.Errorf("解压文件不对: %q %v", b, err)
	}
	// 再次解压遇到同名文件回 409 exists。
	res = h.post("/api/fs/extract", `{"path":`+jq(zp)+`,"dst":`+jq(out)+`}`)
	if res.StatusCode != http.StatusConflict || !strings.Contains(drain(t, res), `"code":"exists"`) {
		t.Errorf("同名冲突应 409 exists, got %d", res.StatusCode)
	}
	// 缺 dst -> 400 bad_path。
	res = h.post("/api/fs/extract", `{"path":`+jq(zp)+`}`)
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(drain(t, res), "bad_path") {
		t.Errorf("缺 dst 应 400 bad_path, got %d", res.StatusCode)
	}
	// zip-slip -> 400 bad_path。
	evil := filepath.Join(h.root, "evil.zip")
	writeTestZip(t, evil, map[string]string{"../escape.txt": "x"})
	out2 := filepath.Join(h.root, "out2")
	if err := os.Mkdir(out2, 0o755); err != nil {
		t.Fatal(err)
	}
	res = h.post("/api/fs/extract", `{"path":`+jq(evil)+`,"dst":`+jq(out2)+`}`)
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(drain(t, res), "bad_path") {
		t.Errorf("zip slip 应 400 bad_path, got %d", res.StatusCode)
	}
}

func decodeBodyRaw(t *testing.T, res *http.Response, dst any) {
	t.Helper()
	if res.Body == nil {
		t.Fatal("空响应")
	}
	decodeBody(t, res, dst)
}
