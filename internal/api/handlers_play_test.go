package api_test

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"litepanel/internal/api"
	"litepanel/internal/filemgr"
)

func TestFSPlayServesNativeMP4WithRange(t *testing.T) {
	h := setUpFiles(t)
	p := filepath.Join(h.root, "v.mp4")
	mp4 := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom0123456789")
	if err := os.WriteFile(p, mp4, 0o644); err != nil {
		t.Fatal(err)
	}
	res := h.req("GET", "/api/fs/play?path="+qs(p), "", map[string]string{"Range": "bytes=4-7"})
	if res.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range 应 206, got %d: %s", res.StatusCode, drain(t, res))
	}
	if ct := res.Header.Get("Content-Type"); ct != "video/mp4" {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.HasPrefix(res.Header.Get("Content-Disposition"), "inline;") {
		t.Errorf("应 inline: %q", res.Header.Get("Content-Disposition"))
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("缺 nosniff")
	}
	if got := drain(t, res); got != "ftyp" {
		t.Errorf("Range body = %q", got)
	}
}

func TestFSPlayTranscodesAVI(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("未安装 ffmpeg，跳过 AVI 转码接口测试")
	}
	h := setUpFiles(t)
	p := filepath.Join(h.root, "clip.avi")
	cmd := exec.Command(bin, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=64x48:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-c:v", "mjpeg", "-c:a", "pcm_s16le", p)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("生成测试 AVI 失败: %v %s", err, out)
	}
	res := h.req("GET", "/api/fs/play?path="+qs(p), "", map[string]string{"Range": "bytes=0-3"})
	if res.StatusCode != http.StatusPartialContent {
		t.Fatalf("AVI 应转码后支持 Range(206), got %d: %s", res.StatusCode, drain(t, res))
	}
	if ct := res.Header.Get("Content-Type"); ct != "video/mp4" {
		t.Errorf("转码响应 Content-Type = %q", ct)
	}
	if !strings.HasPrefix(res.Header.Get("Content-Disposition"), "inline;") {
		t.Errorf("应 inline: %q", res.Header.Get("Content-Disposition"))
	}
	if got := drain(t, res); len(got) != 4 {
		t.Errorf("Range body 长度 = %d", len(got))
	}
	// 第二次完整请求直接命中缓存。
	res2 := h.req("GET", "/api/fs/play?path="+qs(p), "", nil)
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("状态 %d", res2.StatusCode)
	}
	body, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if !strings.Contains(string(body[:min(len(body), 64)]), "ftyp") {
		t.Error("转码输出不是 MP4")
	}
}

func TestFSPlayRejectsNonMediaAndMissing(t *testing.T) {
	h := setUpFiles(t)
	txt := filepath.Join(h.root, "a.txt")
	writeFile(t, txt, "hello")
	if res := h.req("GET", "/api/fs/play?path="+qs(txt), "", nil); res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("文本应 415, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/play?path="+qs(h.root), "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("目录应 400, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/play?path="+qs(filepath.Join(h.root, "nope.mp4")), "", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("缺文件应 404, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/play", "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("缺 path 应 400, got %d", res.StatusCode)
	}
}

func TestFSPlayErrorMapping(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{filemgr.ErrNotMedia, http.StatusUnsupportedMediaType, "not_media"},
		{filemgr.ErrNotRegular, http.StatusBadRequest, "not_regular"},
		{filemgr.ErrTranscodeUnavailable, http.StatusNotImplemented, "transcode_unavailable"},
		{filemgr.ErrTranscodeFailed, http.StatusUnprocessableEntity, "transcode_failed"},
	} {
		h := newHarnessWith(t, func(d *api.Deps) { d.Files = stubFiles{c.err} })
		res := h.do("GET", "/api/fs/play?path=/a", "", "")
		if res.StatusCode != c.status {
			t.Errorf("%v 状态应 %d, got %d", c.err, c.status, res.StatusCode)
			continue
		}
		assertErrorCode(t, res, c.code)
	}
}
