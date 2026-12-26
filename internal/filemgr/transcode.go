package filemgr

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 整文件转码（非浏览器音频转 MP4，以及 HLS 不可用时的视频兜底）。
//
// 浏览器 <video> 只认 MP4(WebM/Ogg) 容器与少数编码；AVI 里的 MJPEG/
// Xvid/MPEG-4 Part 2 + PCM 无论扩展名怎么改都播不了。非原生视频的首选
// 路径是按需 HLS 分片（见 hls.go，前端 hls.js 拖动按时间戳只转目标片）；
// 这里负责整文件转成 H.264 + AAC 的 MP4 并缓存（按 源路径+mtime+大小+
// 配方生成键），再用 ServeContent 按 Range 发给浏览器。
//
// ffmpeg 是可选依赖：没装时返回 ErrTranscodeUnavailable（前端仍可下载
// 到本地播放）；首页列表/图片/音频/MP4 完全不受影响。

// ErrTranscodeUnavailable 表示系统里没有 ffmpeg，无法在线转码。
var ErrTranscodeUnavailable = errors.New("服务器未安装 ffmpeg，无法在线转码播放该视频")

// ErrTranscodeFailed 表示 ffmpeg 执行失败（源文件损坏/无视频流等）。
var ErrTranscodeFailed = errors.New("视频转码失败")

// ErrNotMedia 表示对 /fs/play 请求的不是音视频文件。
var ErrNotMedia = errors.New("不是可在线播放的音视频文件")

const (
	// transcodeRecipe 进缓存键：以后改 ffmpeg 参数时改这里，旧缓存失效。
	transcodeRecipe  = "h264-aac-v1"
	transcodeTimeout = 30 * time.Minute
)

// 同时最多两个转码，口径与视频缩略图一致：避免一页视频被连点后把 CPU
// 打满。只限制真正跑 ffmpeg 的进程，等待缓存/等待同一任务的请求不占位。
var transcodeSem = make(chan struct{}, 2)

type transcodeJob struct {
	done chan struct{}
	err  error
}

// Play 打开一个可在线播放的媒体文件。
//
// 原生支持的类型直接返回源文件（Range 由上层 ServeContent 处理）；
// 浏览器播不了的视频返回转码后的 MP4（同样支持 Range）。调用方负责
// Close 返回的 File。
func (s *Service) Play(ctx context.Context, p string) (Opened, error) {
	op, err := s.Open(ctx, p)
	if err != nil {
		return Opened{}, err
	}
	base := baseMediaType(op.MIME)
	if isNativePlayable(base) {
		return op, nil
	}
	audioOnly := strings.HasPrefix(base, "audio/")
	if !audioOnly && !strings.HasPrefix(base, "video/") {
		op.File.Close()
		return Opened{}, fmt.Errorf("%w: %s", ErrNotMedia, base)
	}
	// 转码只需要源路径与 stat 三元组，先关掉源文件句柄：ffmpeg 自己打开。
	_ = op.File.Close()
	return s.playTranscoded(ctx, op, audioOnly)
}

func isNativePlayable(base string) bool {
	switch base {
	case "video/mp4", "video/webm", "video/ogg":
		return true
	case "audio/mpeg", "audio/mp4", "audio/aac", "audio/ogg",
		"audio/flac", "audio/wav", "audio/x-wav", "audio/webm":
		return true
	}
	return false
}

func (s *Service) transcodeDir() string {
	if s.transcodeRoot != "" {
		return s.transcodeRoot
	}
	return filepath.Join(os.TempDir(), "litepanel-transcode")
}

func transcodeKey(op Opened, audioOnly bool) string {
	kind := "video"
	if audioOnly {
		kind = "audio"
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s|%s",
		op.Path, op.Size, op.ModTime.UnixNano(), kind, transcodeRecipe)))
	return hex.EncodeToString(h[:])
}

func outputName(name string, audioOnly bool) string {
	ext := ".mp4"
	if audioOnly {
		ext = ".m4a"
	}
	// 同名去重：保留原名（去掉旧扩展名）方便浏览器/下载器识别。
	base := name
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	if base == "" {
		base = "video"
	}
	return base + ext
}

func openOutput(path, name, mime string, srcMod time.Time) (Opened, error) {
	f, err := os.Open(path)
	if err != nil {
		return Opened{}, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return Opened{}, err
	}
	return Opened{
		File: f, Name: name, Path: path, Size: fi.Size(), ModTime: srcMod, MIME: mime,
	}, nil
}

func (s *Service) playTranscoded(ctx context.Context, op Opened, audioOnly bool) (Opened, error) {
	key := transcodeKey(op, audioOnly)
	ext := ".mp4"
	mime := "video/mp4"
	if audioOnly {
		ext = ".m4a"
		mime = "audio/mp4"
	}
	finalPath := filepath.Join(s.transcodeDir(), key+ext)
	name := outputName(op.Name, audioOnly)
	return s.getOrTranscode(ctx, op, key, finalPath, name, mime, func(finalPath string) error {
		return s.runTranscode(op, finalPath, audioOnly)
	})
}

// getOrTranscode 是所有服务端转码产物（整文件 MP4 / HLS 分片）共用的
// 缓存 + 单飞调度：缓存命中直接打开；未命中时同一 key 的并发请求
// 共享一个后台任务，任务独立于请求 ctx 继续跑完并落盘。
func (s *Service) getOrTranscode(
	ctx context.Context,
	op Opened,
	key, finalPath, name, mime string,
	run func(finalPath string) error,
) (Opened, error) {
	dir := filepath.Dir(finalPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Opened{}, fmt.Errorf("%w: 创建转码缓存目录失败 (%v)", ErrTranscodeFailed, err)
	}
	// 已转好的直接复用：视频元素/播放器会发多个 Range 或分片请求，
	// 第一次完成后的后续请求（以及重新打开）都不应再跑一遍 ffmpeg。
	if out, err := openOutput(finalPath, name, mime, op.ModTime); err == nil {
		return out, nil
	}

	// 同一个源文件的并发请求合并成一个转码任务，否则浏览器一次打开
	// 能起两三个 ffmpeg 抢同一份 CPU/临时文件。
	s.transcodeMu.Lock()
	if s.transcodeJobs == nil {
		s.transcodeJobs = make(map[string]*transcodeJob)
	}
	if j, ok := s.transcodeJobs[key]; ok {
		s.transcodeMu.Unlock()
		return s.waitTranscode(ctx, j, finalPath, name, mime, op.ModTime)
	}
	// 持锁复查一次缓存：上一个任务可能刚好在我们第一次 openOutput 之后
	// 完成并删除了任务表项，不复查会白再转一遍。
	if out, err := openOutput(finalPath, name, mime, op.ModTime); err == nil {
		s.transcodeMu.Unlock()
		return out, nil
	}
	j := &transcodeJob{done: make(chan struct{})}
	s.transcodeJobs[key] = j
	s.transcodeMu.Unlock()

	// 转码独立于请求上下文：播放器的第一个请求常因预加载/切页被取消，
	// 若跟着取消会把转到一半的临时文件丢掉，下一次又重头来。等待者
	// 可以按自己的 ctx 离开，转码继续跑完并落缓存。
	go func() {
		err := run(finalPath)
		s.transcodeMu.Lock()
		j.err = err
		delete(s.transcodeJobs, key)
		close(j.done)
		s.transcodeMu.Unlock()
	}()
	return s.waitTranscode(ctx, j, finalPath, name, mime, op.ModTime)
}

func (s *Service) waitTranscode(
	ctx context.Context,
	j *transcodeJob,
	finalPath, name, mime string,
	srcMod time.Time,
) (Opened, error) {
	select {
	case <-ctx.Done():
		return Opened{}, ctx.Err()
	case <-j.done:
	}
	if j.err != nil {
		return Opened{}, j.err
	}
	return openOutput(finalPath, name, mime, srcMod)
}

func (s *Service) runTranscode(op Opened, finalPath string, audioOnly bool) error {
	return s.runFFmpegFile(finalPath, ".transcode-*.mp4", transcodeTimeout, true, func(tmpPath string) []string {
		args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", op.Path}
		if audioOnly {
			args = append(args,
				"-vn",
				"-c:a", "aac", "-b:a", "192k", "-ac", "2",
				"-movflags", "+faststart", tmpPath,
			)
		} else {
			args = append(args,
				"-map", "0:v:0?", "-map", "0:a:0?",
				// yuv420p 的 H.264 兼容性最广；奇数尺寸会被 libx264 拒绝，
				// 向下取偶（不放大）。
				"-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2",
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "128k", "-ac", "2",
				"-movflags", "+faststart", tmpPath,
			)
		}
		return args
	})
}

// runFFmpegFile 执行一次 ffmpeg 并原子落盘：先写同目录临时文件，成功且
// 非空后 rename 成 finalPath，失败清理临时文件。输出格式由 buildArgs 末尾
// 显式指定（不能靠临时文件扩展名碰运气）。
func (s *Service) runFFmpegFile(
	finalPath, tmpPattern string,
	timeout time.Duration,
	prune bool,
	buildArgs func(tmpPath string) []string,
) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ErrTranscodeUnavailable
	}
	transcodeSem <- struct{}{}
	defer func() { <-transcodeSem }()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	tmp, err := os.CreateTemp(filepath.Dir(finalPath), tmpPattern)
	if err != nil {
		return fmt.Errorf("%w: 创建临时文件失败 (%v)", ErrTranscodeFailed, err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, buildArgs(tmpPath)...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("%w: 转码超时（超过 %s）", ErrTranscodeFailed, timeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%w: %s", ErrTranscodeFailed, msg)
	}
	if fi, err := os.Stat(tmpPath); err != nil || fi.Size() == 0 {
		return fmt.Errorf("%w: ffmpeg 没有产出有效文件", ErrTranscodeFailed)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return fmt.Errorf("%w: 保存转码结果失败 (%v)", ErrTranscodeFailed, err)
	}
	if prune {
		s.pruneTranscodeDir(filepath.Dir(finalPath), finalPath)
	}
	return nil
}

// pruneTranscodeDir 限制转码缓存占用，避免长期运行把面板目录撑满。
// 删除失败不影响本次播放（缓存只是加速项）。
func (s *Service) pruneTranscodeDir(dir, keep string) {
	const (
		maxAge   = 7 * 24 * time.Hour
		maxBytes = int64(1 << 30)
	)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	var items []item
	var total int64
	now := time.Now()
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if p != keep && now.Sub(info.ModTime()) > maxAge {
			_ = os.Remove(p)
			continue
		}
		items = append(items, item{path: p, size: info.Size(), mod: info.ModTime()})
		total += info.Size()
	}
	if total <= maxBytes {
		return
	}
	// 超过上限：从最旧的开始删，keep（刚转完的当前文件）留到最后也不删。
	for total > maxBytes {
		oldest := -1
		for i, it := range items {
			if it.path == keep {
				continue
			}
			if oldest < 0 || it.mod.Before(items[oldest].mod) {
				oldest = i
			}
		}
		if oldest < 0 {
			return
		}
		_ = os.Remove(items[oldest].path)
		total -= items[oldest].size
		items = append(items[:oldest], items[oldest+1:]...)
	}
}
