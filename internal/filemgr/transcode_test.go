package filemgr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func writeAVI(t *testing.T, path string) {
	t.Helper()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("未安装 ffmpeg，跳过视频转码测试")
	}
	cmd := exec.Command(bin, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=64x48:rate=10:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-c:v", "mjpeg", "-c:a", "pcm_s16le", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("生成测试 AVI 失败: %v %s", err, out)
	}
}

func TestPlayNativeMP4WithoutFfmpeg(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "native.mp4")
	mp4 := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	if err := os.WriteFile(p, mp4, 0o644); err != nil {
		t.Fatal(err)
	}
	// 装一个不存在的 PATH：原生 MP4 不应该依赖 ffmpeg。
	t.Setenv("PATH", t.TempDir())
	svc := NewService(Options{TranscodeRoot: filepath.Join(dir, "tc")})
	op, err := svc.Play(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	defer op.File.Close()
	if op.MIME != "video/mp4" || op.Name != "native.mp4" {
		t.Errorf("原生 MP4 应原样返回: %+v", op)
	}
	got, _ := io.ReadAll(op.File)
	if !bytes.Equal(got, mp4) {
		t.Errorf("body 被改动了")
	}
}

func TestPlayRejectsNonMedia(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{TranscodeRoot: filepath.Join(dir, "tc")})
	if _, err := svc.Play(context.Background(), p); !errors.Is(err, ErrNotMedia) {
		t.Errorf("文本文件应 ErrNotMedia, got %v", err)
	}
}

func TestPlayTranscodesAVIAndCaches(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "clip.avi")
	writeAVI(t, p)
	tcRoot := filepath.Join(dir, "tc")
	svc := NewService(Options{TranscodeRoot: tcRoot})

	op, err := svc.Play(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if op.MIME != "video/mp4" || op.Name != "clip.mp4" {
		t.Errorf("转码结果元信息不对: %+v", op)
	}
	data, err := io.ReadAll(op.File)
	op.File.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 || !bytes.Contains(data[:min(len(data), 64)], []byte("ftyp")) {
		t.Errorf("输出不像 MP4（缺 ftyp）")
	}
	entries, err := os.ReadDir(tcRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("缓存目录应只有 1 个文件, got %d", len(entries))
	}
	before, _ := os.Stat(op.Path)

	// 第二次播放直接复用缓存，不再重写文件。
	time.Sleep(20 * time.Millisecond)
	op2, err := svc.Play(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	defer op2.File.Close()
	after, _ := os.Stat(op2.Path)
	if op2.Path != op.Path || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("第二次应复用缓存而不是重新转码")
	}
}

func TestPlayConcurrentRequestsShareTranscode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "clip.avi")
	writeAVI(t, p)
	tcRoot := filepath.Join(dir, "tc")
	svc := NewService(Options{TranscodeRoot: tcRoot})
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, err := svc.Play(context.Background(), p)
			if err != nil {
				errs <- err
				return
			}
			defer op.File.Close()
			if op.MIME != "video/mp4" {
				errs <- errors.New("MIME 不是 video/mp4")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(tcRoot)
	if len(entries) != 1 {
		t.Errorf("并发播放同一文件应只产出一个缓存, got %d", len(entries))
	}
}

func TestPlayTranscodeUnavailableWithoutFfmpeg(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "clip.avi")
	writeAVI(t, p)
	t.Setenv("PATH", t.TempDir())
	svc := NewService(Options{TranscodeRoot: filepath.Join(dir, "tc")})
	if _, err := svc.Play(context.Background(), p); !errors.Is(err, ErrTranscodeUnavailable) {
		t.Errorf("无 ffmpeg 应 ErrTranscodeUnavailable, got %v", err)
	}
}
