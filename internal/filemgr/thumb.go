package filemgr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dhowden/tag"
	"github.com/gabriel-vasile/mimetype"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// 文件列表缩略图：图片/视频取一帧、音频取内嵌专辑封面。
//
// 类型判定仍走 mimetype（与列表/下载同一个口径）；图片解码用标准库 +
// x/image 的扩展解码器；音频元数据与封面用 github.com/dhowden/tag
// （MP3/FLAC/M4A/OGG）；视频帧需要用 ffmpeg（可选依赖，没装就返回
// ErrNoThumb，前端退回类型图标）。

// ErrNoThumb 表示该文件拿不到缩略图（不支持的类型、没有封面、没装
// ffmpeg、解码失败等）。API 映射 404 no_thumbnail，前端 <img> onerror
// 退回类型图标。
var ErrNoThumb = errors.New("无法生成缩略图")

const (
	thumbMaxSide  = 160
	thumbCacheMax = 256
	// 解码前先看尺寸：防止几万×几万的解压炸弹把内存打爆。
	thumbMaxPixels = 60_000_000
	maxSVGBytes    = 1 << 20
)

// Thumbnail 是一张可直接作为响应体发送的缩略图。
type Thumbnail struct {
	Data    []byte
	MIME    string
	ModTime time.Time
}

// 视频缩略图一次最多跑两个 ffmpeg：一个目录里几十个视频同时打开，
// 不限制会瞬间起几十个转码进程把机器拖死。
var videoThumbSem = make(chan struct{}, 2)

// Thumb 返回 path 的缩略图（带按 路径+mtime+大小 的内存缓存）。
func (s *Service) Thumb(ctx context.Context, p string) (Thumbnail, error) {
	if err := ctx.Err(); err != nil {
		return Thumbnail{}, err
	}
	if vp, ok, aerr := s.archivePathOf(p); aerr != nil {
		return Thumbnail{}, aerr
	} else if ok && vp.inner != "" {
		op, oerr := s.openArchiveEntry(ctx, vp)
		if oerr != nil {
			return Thumbnail{}, oerr
		}
		cached := op.Path
		_ = op.File.Close()
		return s.Thumb(ctx, cached)
	}
	full, err := AbsClean(p)
	if err != nil {
		return Thumbnail{}, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return Thumbnail{}, err
	}
	if fi.IsDir() {
		return Thumbnail{}, fmt.Errorf("%w: %s", ErrIsDirectory, full)
	}
	if !fi.Mode().IsRegular() {
		return Thumbnail{}, fmt.Errorf("%w: %s", ErrNotRegular, full)
	}
	cacheKey := fmt.Sprintf("%s|%d|%d", full, fi.ModTime().UnixNano(), fi.Size())
	if cached, ok := s.getThumbCache(cacheKey); ok {
		return cached, nil
	}
	f, err := os.Open(full)
	if err != nil {
		return Thumbnail{}, err
	}
	defer f.Close()

	m, err := mimetype.DetectReader(f)
	if err != nil {
		return Thumbnail{}, fmt.Errorf("识别文件类型失败 (%v): %w", p, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Thumbnail{}, fmt.Errorf("重置读取位置失败 (%v): %w", p, err)
	}
	mt := m.String()
	base := baseMediaType(mt)

	var data []byte
	var outMIME string
	switch {
	case base == "image/svg+xml":
		if fi.Size() > maxSVGBytes {
			return Thumbnail{}, ErrNoThumb
		}
		data, err = io.ReadAll(io.LimitReader(f, maxSVGBytes+1))
		if err != nil || len(data) > maxSVGBytes {
			return Thumbnail{}, ErrNoThumb
		}
		outMIME = "image/svg+xml"
	case len(base) > 6 && base[:6] == "image/":
		data, err = thumbFromImage(f)
		outMIME = "image/jpeg"
	case len(base) > 6 && base[:6] == "video/":
		data, err = videoThumb(ctx, full)
		outMIME = "image/jpeg"
	case len(base) > 6 && base[:6] == "audio/":
		data, err = audioCoverThumb(f)
		outMIME = "image/jpeg"
	default:
		return Thumbnail{}, ErrNoThumb
	}
	if err != nil {
		if errors.Is(err, ErrNoThumb) {
			return Thumbnail{}, err
		}
		return Thumbnail{}, fmt.Errorf("%w: %v", ErrNoThumb, err)
	}
	th := Thumbnail{Data: data, MIME: outMIME, ModTime: fi.ModTime()}
	s.putThumbCache(cacheKey, th)
	return th, nil
}

func baseMediaType(mt string) string {
	if i := strings.IndexByte(mt, ';'); i >= 0 {
		return strings.TrimSpace(mt[:i])
	}
	return mt
}

func (s *Service) getThumbCache(key string) (Thumbnail, bool) {
	s.thumbMu.Lock()
	defer s.thumbMu.Unlock()
	if s.thumbCache == nil {
		return Thumbnail{}, false
	}
	th, ok := s.thumbCache[key]
	return th, ok
}

func (s *Service) putThumbCache(key string, th Thumbnail) {
	s.thumbMu.Lock()
	defer s.thumbMu.Unlock()
	if s.thumbCache == nil {
		s.thumbCache = make(map[string]Thumbnail)
	}
	// 满了整表清空而不是上 LRU：缩略图很小、重建代价低，不值得为此
	// 引入一套链表/淘汰逻辑；清空后最坏也就是下一次列表重新生成几张。
	if len(s.thumbCache) >= thumbCacheMax {
		s.thumbCache = make(map[string]Thumbnail)
	}
	s.thumbCache[key] = th
}

// thumbFromImage 解码一张图片并缩到最大边 thumbMaxSide 的 JPEG。
func thumbFromImage(f *os.File) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, ErrNoThumb
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > thumbMaxPixels {
		return nil, ErrNoThumb
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, ErrNoThumb
	}
	return encodeThumb(src)
}

// audioCoverThumb 从音频元数据里取内嵌封面（MP3/FLAC/M4A/OGG）。
func audioCoverThumb(f *os.File) ([]byte, error) {
	m, err := tag.ReadFrom(f)
	if err != nil {
		return nil, ErrNoThumb
	}
	pic := m.Picture()
	if pic == nil || len(pic.Data) == 0 {
		return nil, ErrNoThumb
	}
	img, _, err := image.Decode(bytes.NewReader(pic.Data))
	if err != nil {
		return nil, ErrNoThumb
	}
	return encodeThumb(img)
}

func encodeThumb(src image.Image) ([]byte, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, ErrNoThumb
	}
	dw, dh := w, h
	if w >= h && w > thumbMaxSide {
		dw = thumbMaxSide
		dh = max(1, h*thumbMaxSide/w)
	} else if h > w && h > thumbMaxSide {
		dh = thumbMaxSide
		dw = max(1, w*thumbMaxSide/h)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// 先铺深色底：透明 PNG 直接编 JPEG 会变成纯黑，和面板深色背景也不搭。
	bg := color.RGBA{R: 0x20, G: 0x21, B: 0x24, A: 0xff}
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			dst.SetRGBA(x, y, bg)
		}
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// videoThumb 调 ffmpeg 抓一帧。找不到 ffmpeg（或抓帧失败）就是 ErrNoThumb，
// 前端退回视频图标 —— 视频缩略图是增强项，不能让没装 ffmpeg 的机器报错。
func videoThumb(ctx context.Context, full string) ([]byte, error) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, ErrNoThumb
	}
	select {
	case videoThumbSem <- struct{}{}:
		defer func() { <-videoThumbSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// 先取 0.5s 处的帧（第一帧经常是黑屏），太短的视频退回首帧。
	for _, ss := range []string{"0.5", "0"} {
		cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		cmd := exec.CommandContext(cctx, bin,
			"-v", "error",
			"-ss", ss,
			"-i", full,
			"-frames:v", "1",
			"-vf", "scale=160:160:force_original_aspect_ratio=decrease",
			"-f", "image2pipe",
			"-vcodec", "mjpeg",
			"pipe:1",
		)
		out, err := cmd.Output()
		cancel()
		if err == nil && len(out) > 0 {
			return out, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, ErrNoThumb
}
