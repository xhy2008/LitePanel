package filemgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// HLS 按需分片转码（浏览器不能原生播放的 AVI/MKV 等视频）。
//
// 与整文件 MP4 转码不同：先 ffprobe 拿时长生成 VOD 播放列表；前端 hls.js
// 拖动进度条时按时间请求某个分片，后端才用 ffmpeg -ss/-t 只转这一段
// （MPEG-TS，H.264+AAC），立即返回。首次起播只需等第一个 4 秒分片，
// 不用等整个视频转完；分片按 源路径+mtime+大小+序号 缓存在 /tmp 内存盘。

// ErrBadSegment 表示 HLS 分片序号非法（负数或超出总片数）。API 映射 400。
var ErrBadSegment = errors.New("分片序号不合法")

const (
	// hlsRecipe 进缓存键：以后改分片参数时改这里，旧缓存自动失效。
	hlsRecipe         = "hls-h264-aac-v1"
	hlsSegmentSeconds = 4.0
	hlsSegmentTimeout = 2 * time.Minute
	hlsProbeTimeout   = 10 * time.Second
)

// HLSManifest 是一个可直接响应的 VOD 播放列表及其元信息。
type HLSManifest struct {
	Duration     float64
	SegmentCount int
	Content      string
}

type hlsMetaEntry struct {
	duration float64
}

func (s *Service) openVideo(ctx context.Context, p string) (Opened, error) {
	op, err := s.Open(ctx, p)
	if err != nil {
		return Opened{}, err
	}
	base := baseMediaType(op.MIME)
	_ = op.File.Close()
	if !strings.HasPrefix(base, "video/") {
		return Opened{}, fmt.Errorf("%w: %s", ErrNotMedia, base)
	}
	return op, nil
}

// HLSPlaylist 生成 VOD 播放列表。
func (s *Service) HLSPlaylist(ctx context.Context, p string) (HLSManifest, error) {
	op, err := s.openVideo(ctx, p)
	if err != nil {
		return HLSManifest{}, err
	}
	duration, err := s.probeVideoDuration(ctx, op)
	if err != nil {
		return HLSManifest{}, err
	}
	count := hlsSegmentCount(duration)
	var b strings.Builder
	target := int(math.Ceil(hlsSegmentSeconds))
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n", target)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n")
	q := url.QueryEscape(op.Path)
	for i := 0; i < count; i++ {
		start := float64(i) * hlsSegmentSeconds
		d := math.Min(hlsSegmentSeconds, duration-start)
		if d <= 0 {
			continue
		}
		fmt.Fprintf(&b, "#EXTINF:%.6f,\nsegment?path=%s&index=%d\n", d, q, i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return HLSManifest{Duration: duration, SegmentCount: count, Content: b.String()}, nil
}

// HLSSegment 取第 index 个分片（必要时用 ffmpeg 即时转这一段）。
func (s *Service) HLSSegment(ctx context.Context, p string, index int) (Opened, error) {
	if index < 0 {
		return Opened{}, fmt.Errorf("%w: %d", ErrBadSegment, index)
	}
	op, err := s.openVideo(ctx, p)
	if err != nil {
		return Opened{}, err
	}
	duration, err := s.probeVideoDuration(ctx, op)
	if err != nil {
		return Opened{}, err
	}
	count := hlsSegmentCount(duration)
	if index >= count {
		return Opened{}, fmt.Errorf("%w: %d（共 %d 片）", ErrBadSegment, index, count)
	}
	start := float64(index) * hlsSegmentSeconds
	segDur := math.Min(hlsSegmentSeconds, duration-start)
	if segDur <= 0 {
		return Opened{}, fmt.Errorf("%w: %d", ErrBadSegment, index)
	}

	key := hlsSegmentKey(op, index)
	finalPath := filepath.Join(s.transcodeDir(), key+".ts")
	name := outputName(op.Name, false)
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	name = fmt.Sprintf("%s-%05d.ts", name, index)
	// 每 16 片顺手清理一次缓存，避免长视频每次生成分片都扫一遍目录。
	return s.getOrTranscode(ctx, op, key, finalPath, name, "video/mp2t", func(finalPath string) error {
		return s.runFFmpegFile(finalPath, ".hls-*.ts", hlsSegmentTimeout, index%16 == 0,
			func(tmpPath string) []string {
				return []string{
					"-hide_banner", "-loglevel", "error", "-y",
					"-ss", strconv.FormatFloat(start, 'f', 3, 64),
					"-t", strconv.FormatFloat(segDur, 'f', 3, 64),
					"-i", op.Path,
					"-map", "0:v:0?", "-map", "0:a:0?",
					"-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2",
					"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p",
					"-c:a", "aac", "-b:a", "128k", "-ac", "2",
					// 让每片 PTS 落在它在整条时间线上的绝对位置：
					// 独立启动的 ffmpeg 默认从 0 开始，hls.js 拼接
					// 相邻分片时会时间线错位/回跳。
					"-output_ts_offset", strconv.FormatFloat(start, 'f', 3, 64),
					"-f", "mpegts", tmpPath,
				}
			})
	})
}

func hlsSegmentCount(duration float64) int {
	n := int(math.Ceil(duration / hlsSegmentSeconds))
	if n < 1 {
		n = 1
	}
	return n
}

func hlsSegmentKey(op Opened, index int) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s|%.3f|%d",
		op.Path, op.Size, op.ModTime.UnixNano(), hlsRecipe, hlsSegmentSeconds, index)))
	return hex.EncodeToString(h[:])
}

// probeVideoDuration 用 ffprobe 快速读容器时长（只在头部/索引上工作，
// 不会像解码那样扫描全片），并缓存在内存里避免每个分片都起一次进程。
func (s *Service) probeVideoDuration(ctx context.Context, op Opened) (float64, error) {
	key := fmt.Sprintf("%s|%d|%d", op.Path, op.Size, op.ModTime.UnixNano())
	s.hlsMetaMu.Lock()
	if e, ok := s.hlsMeta[key]; ok {
		s.hlsMetaMu.Unlock()
		return e.duration, nil
	}
	s.hlsMetaMu.Unlock()

	bin, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, ErrTranscodeUnavailable
	}
	pctx, cancel := context.WithTimeout(ctx, hlsProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(pctx, bin,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		op.Path,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if pctx.Err() == context.DeadlineExceeded {
			return 0, fmt.Errorf("%w: 读取视频信息超时", ErrTranscodeFailed)
		}
		msg := strings.TrimSpace(string(out))
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return 0, fmt.Errorf("%w: %s", ErrTranscodeFailed, msg)
	}
	duration, perr := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if perr != nil || math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 {
		return 0, fmt.Errorf("%w: 无法读取视频时长", ErrTranscodeFailed)
	}
	s.hlsMetaMu.Lock()
	if s.hlsMeta == nil || len(s.hlsMeta) >= 256 {
		s.hlsMeta = make(map[string]hlsMetaEntry)
	}
	s.hlsMeta[key] = hlsMetaEntry{duration: duration}
	s.hlsMetaMu.Unlock()
	return duration, nil
}
