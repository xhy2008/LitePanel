package filemgr

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 100, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestThumbImageResizes(t *testing.T) {
	svc := NewService(Options{})
	p := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(p, pngBytes(t, 400, 200), 0o644); err != nil {
		t.Fatal(err)
	}
	th, err := svc.Thumb(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if th.MIME != "image/jpeg" {
		t.Errorf("MIME = %q", th.MIME)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(th.Data))
	if err != nil {
		t.Fatalf("输出不是有效 JPEG: %v", err)
	}
	if cfg.Width != 160 || cfg.Height != 80 {
		t.Errorf("缩略图尺寸 = %dx%d, 期望 160x80", cfg.Width, cfg.Height)
	}
	if th.ModTime.IsZero() {
		t.Error("ModTime 不应为零")
	}
}

func TestThumbSVGReturnsVector(t *testing.T) {
	svc := NewService(Options{})
	p := filepath.Join(t.TempDir(), "logo.svg")
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`
	if err := os.WriteFile(p, []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
	th, err := svc.Thumb(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if th.MIME != "image/svg+xml" || string(th.Data) != svg {
		t.Errorf("SVG 应原样返回: %q %q", th.MIME, th.Data)
	}
}

func syncsafe(n int) []byte {
	return []byte{
		byte((n >> 21) & 0x7f), byte((n >> 14) & 0x7f),
		byte((n >> 7) & 0x7f), byte(n & 0x7f),
	}
}

// 手拼一个带 ID3v2.3 APIC 封面的最小 MP3 文件（测试不依赖外部工具）。
func mp3WithCover(t *testing.T, cover []byte) []byte {
	t.Helper()
	payload := []byte{0} // ISO-8859-1 编码
	payload = append(payload, []byte("image/png")...)
	payload = append(payload, 0, 3, 0) // NUL、front cover、空描述
	payload = append(payload, cover...)
	frame := []byte("APIC")
	n := len(payload)
	frame = append(frame, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	frame = append(frame, 0, 0)
	frame = append(frame, payload...)
	out := []byte("ID3")
	out = append(out, 3, 0, 0)
	out = append(out, syncsafe(len(frame))...)
	out = append(out, frame...)
	out = append(out, 0xff, 0xfb, 0x90, 0x64) // 一个最小 MPEG 帧头
	return out
}

func TestThumbAudioAlbumArt(t *testing.T) {
	svc := NewService(Options{})
	p := filepath.Join(t.TempDir(), "song.mp3")
	if err := os.WriteFile(p, mp3WithCover(t, pngBytes(t, 300, 300)), 0o644); err != nil {
		t.Fatal(err)
	}
	th, err := svc.Thumb(context.Background(), p)
	if err != nil {
		t.Fatalf("应能取出专辑封面: %v", err)
	}
	if th.MIME != "image/jpeg" {
		t.Errorf("MIME = %q", th.MIME)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(th.Data))
	if err != nil {
		t.Fatalf("封面缩略图不是有效 JPEG: %v", err)
	}
	if cfg.Width != 160 || cfg.Height != 160 {
		t.Errorf("尺寸 = %dx%d", cfg.Width, cfg.Height)
	}
}

func TestThumbAudioWithoutCoverIsNoThumb(t *testing.T) {
	svc := NewService(Options{})
	p := filepath.Join(t.TempDir(), "x.wav")
	if err := os.WriteFile(p, []byte("RIFF\x24\x00\x00\x00WAVEfmt "), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Thumb(context.Background(), p); !errors.Is(err, ErrNoThumb) {
		t.Errorf("无封面音频应 ErrNoThumb, got %v", err)
	}
}

func TestThumbVideoWithFfmpeg(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("未安装 ffmpeg，跳过视频帧提取")
	}
	svc := NewService(Options{})
	dir := t.TempDir()
	p := filepath.Join(dir, "v.mp4")
	cmd := exec.Command(bin, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=red:s=64x48:d=1",
		"-pix_fmt", "yuv420p", "-c:v", "libx264", p, "-y")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("生成测试视频失败: %v %s", err, out)
	}
	th, err := svc.Thumb(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(th.Data))
	if err != nil {
		t.Fatalf("视频缩略图不是有效 JPEG: %v", err)
	}
	if cfg.Width > 160 || cfg.Height > 160 {
		t.Errorf("尺寸超限: %dx%d", cfg.Width, cfg.Height)
	}
}

func TestThumbErrors(t *testing.T) {
	svc := NewService(Options{})
	dir := t.TempDir()
	if _, err := svc.Thumb(context.Background(), dir); !errors.Is(err, ErrIsDirectory) {
		t.Errorf("目录应 ErrIsDirectory, got %v", err)
	}
	if _, err := svc.Thumb(context.Background(), filepath.Join(dir, "nope")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("缺文件应 fs.ErrNotExist, got %v", err)
	}
	txt := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(txt, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Thumb(context.Background(), txt); !errors.Is(err, ErrNoThumb) {
		t.Errorf("文本文件应 ErrNoThumb, got %v", err)
	}
}
