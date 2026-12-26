package filemgr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeHLSFixtureAVI(t *testing.T, path string, seconds float64) {
	t.Helper()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("未安装 ffmpeg，跳过 HLS 测试")
	}
	cmd := exec.Command(bin, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc=size=64x48:rate=10:duration=%g", seconds),
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:sample_rate=44100:duration=%g", seconds),
		"-c:v", "mjpeg", "-c:a", "pcm_s16le", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("生成测试 AVI 失败: %v %s", err, out)
	}
}

func TestHLSPlaylistFromAVI(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "clip.avi")
	writeHLSFixtureAVI(t, p, 5.2)
	svc := NewService(Options{TranscodeRoot: filepath.Join(dir, "tc")})

	m, err := svc.HLSPlaylist(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Duration < 5.0 || m.Duration > 5.4 {
		t.Errorf("duration = %v", m.Duration)
	}
	if m.SegmentCount != 2 {
		t.Errorf("5.2s / 4s 应 2 片, got %d", m.SegmentCount)
	}
	for _, want := range []string{
		"#EXTM3U", "#EXT-X-VERSION:3", "#EXT-X-TARGETDURATION:4",
		"#EXT-X-PLAYLIST-TYPE:VOD", "#EXT-X-ENDLIST",
		"#EXTINF:4.000000,", "index=0", "index=1", "segment?path=",
	} {
		if !strings.Contains(m.Content, want) {
			t.Errorf("playlist 缺 %q:\n%s", want, m.Content)
		}
	}
}

func TestHLSSegmentTranscodesAndCaches(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "clip.avi")
	writeHLSFixtureAVI(t, p, 5.2)
	tcRoot := filepath.Join(dir, "tc")
	svc := NewService(Options{TranscodeRoot: tcRoot})
	ctx := context.Background()

	seg, err := svc.HLSSegment(ctx, p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if seg.MIME != "video/mp2t" {
		t.Errorf("MIME = %q", seg.MIME)
	}
	data, err := io.ReadAll(seg.File)
	seg.File.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 188 || data[0] != 0x47 {
		t.Errorf("不是 MPEG-TS（len=%d first=%x）", len(data), data[0])
	}
	entries, _ := os.ReadDir(tcRoot)
	if len(entries) != 1 {
		t.Fatalf("缓存目录应 1 个分片, got %d", len(entries))
	}
	before, _ := os.Stat(seg.Path)
	time.Sleep(20 * time.Millisecond)

	// 第二次直接复用缓存，不再重写。
	seg2, err := svc.HLSSegment(ctx, p, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer seg2.File.Close()
	after, _ := os.Stat(seg2.Path)
	if seg2.Path != seg.Path || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("第二次应命中缓存")
	}

	// 第二片也能独立生成。
	segB, err := svc.HLSSegment(ctx, p, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer segB.File.Close()
	if _, err := segB.File.Read(make([]byte, 1)); err != nil {
		t.Errorf("第二片读失败: %v", err)
	}
}

func TestHLSSegmentValidationAndErrors(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "clip.avi")
	writeHLSFixtureAVI(t, p, 5.2)
	txt := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(txt, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{TranscodeRoot: filepath.Join(dir, "tc")})
	ctx := context.Background()

	if _, err := svc.HLSSegment(ctx, p, -1); !errors.Is(err, ErrBadSegment) {
		t.Errorf("负序号应 ErrBadSegment, got %v", err)
	}
	if _, err := svc.HLSSegment(ctx, p, 9); !errors.Is(err, ErrBadSegment) {
		t.Errorf("越界序号应 ErrBadSegment, got %v", err)
	}
	if _, err := svc.HLSSegment(ctx, txt, 0); !errors.Is(err, ErrNotMedia) {
		t.Errorf("文本应 ErrNotMedia, got %v", err)
	}
	if _, err := svc.HLSPlaylist(ctx, txt); !errors.Is(err, ErrNotMedia) {
		t.Errorf("文本 playlist 应 ErrNotMedia, got %v", err)
	}
}

func TestHLSUnavailableWithoutFfprobe(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "clip.avi")
	writeHLSFixtureAVI(t, p, 1)
	t.Setenv("PATH", t.TempDir())
	svc := NewService(Options{TranscodeRoot: filepath.Join(dir, "tc")})
	if _, err := svc.HLSPlaylist(context.Background(), p); !errors.Is(err, ErrTranscodeUnavailable) {
		t.Errorf("无 ffprobe 应 ErrTranscodeUnavailable, got %v", err)
	}
}
