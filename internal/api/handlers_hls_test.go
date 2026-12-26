package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"litepanel/internal/api"
	"litepanel/internal/filemgr"
)

func writeHLSAPIAVI(t *testing.T, path string) {
	t.Helper()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("未安装 ffmpeg，跳过 HLS 接口测试")
	}
	cmd := exec.Command(bin, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=64x48:rate=10:duration=5",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=5",
		"-c:v", "mjpeg", "-c:a", "pcm_s16le", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("生成测试 AVI 失败: %v %s", err, out)
	}
}

func TestFSHLSPlaylistAndSegment(t *testing.T) {
	h := setUpFiles(t)
	p := filepath.Join(h.root, "clip.avi")
	writeHLSAPIAVI(t, p)

	res := h.req("GET", "/api/fs/hls/playlist?path="+url.QueryEscape(p), "", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("playlist 状态 %d: %s", res.StatusCode, drain(t, res))
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/vnd.apple.mpegurl" {
		t.Errorf("Content-Type = %q", ct)
	}
	body := drain(t, res)
	if !strings.Contains(body, "#EXTM3U") || !strings.Contains(body, "#EXT-X-ENDLIST") || !strings.Contains(body, "index=1") {
		t.Errorf("playlist 内容不对:\n%s", body)
	}

	res = h.req("GET", "/api/fs/hls/segment?path="+url.QueryEscape(p)+"&index=0", "", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("segment 状态 %d: %s", res.StatusCode, drain(t, res))
	}
	if ct := res.Header.Get("Content-Type"); ct != "video/mp2t" {
		t.Errorf("segment Content-Type = %q", ct)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("segment Cache-Control = %q", cc)
	}
	seg := drain(t, res)
	if len(seg) < 188 || seg[0] != 0x47 {
		t.Errorf("segment 不是 MPEG-TS (len=%d)", len(seg))
	}

	// 越界与非法序号
	if res := h.req("GET", "/api/fs/hls/segment?path="+url.QueryEscape(p)+"&index=99", "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("越界 index 应 400, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/hls/segment?path="+url.QueryEscape(p)+"&index=x", "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("非数字 index 应 400, got %d", res.StatusCode)
	}
}

func TestFSHLSErrors(t *testing.T) {
	h := setUpFiles(t)
	txt := filepath.Join(h.root, "a.txt")
	writeFile(t, txt, "hello")
	if res := h.req("GET", "/api/fs/hls/playlist?path="+url.QueryEscape(txt), "", nil); res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("文本 playlist 应 415, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/hls/segment?path="+url.QueryEscape(txt)+"&index=0", "", nil); res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("文本 segment 应 415, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/hls/playlist?path="+url.QueryEscape(h.root), "", nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("目录 playlist 应 400, got %d", res.StatusCode)
	}
	if res := h.req("GET", "/api/fs/hls/segment?path="+url.QueryEscape(filepath.Join(h.root, "nope.avi"))+"&index=0", "", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("缺文件 segment 应 404, got %d", res.StatusCode)
	}
}

func TestFSHLSErrorMapping(t *testing.T) {
	h := newHarnessWith(t, func(d *api.Deps) { d.Files = stubFiles{fmt.Errorf("%w: 0", filemgr.ErrBadSegment)} })
	res := h.do("GET", "/api/fs/hls/segment?path=/a&index=0", "", "")
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("ErrBadSegment 应 400, got %d", res.StatusCode)
	}
	assertErrorCode(t, res, "bad_segment")
}
