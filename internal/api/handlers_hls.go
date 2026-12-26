package api

import (
	"io"
	"net/http"
	"strconv"
)

// HLS 按需分片端点（浏览器不能原生播放的视频，由 hls.js 接管）。
//
// 播放列表是标准 VOD .m3u8；分片是独立 MPEG-TS（H.264+AAC），
// 前端拖动进度条时 hls.js 只请求对应时间分片，后端 ffmpeg -ss/-t
// 即时转这一段并缓存。原生 MP4/WebM 不经过这里，仍走 /fs/play 直连。
func handleFSHLSPlaylist(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := queryPath(w, r)
		if !ok {
			return
		}
		m, err := svc.HLSPlaylist(r.Context(), p)
		if err != nil {
			writeFSError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		// 列表是源文件时长实时探测出来的，不能缓存旧的（源被替换后分片
		// 序号也会变）；分片本身带源 mtime 的服务端缓存。
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, m.Content)
	}
}

func handleFSHLSSegment(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := queryPath(w, r)
		if !ok {
			return
		}
		raw := r.URL.Query().Get("index")
		index, err := strconv.Atoi(raw)
		if err != nil || index < 0 {
			writeError(w, http.StatusBadRequest, "bad_segment", "分片序号不合法")
			return
		}
		seg, err := svc.HLSSegment(r.Context(), p, index)
		if err != nil {
			writeFSError(w, err)
			return
		}
		defer seg.File.Close()
		w.Header().Set("Content-Type", seg.MIME)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, seg.Name, seg.ModTime, seg.File)
	}
}
