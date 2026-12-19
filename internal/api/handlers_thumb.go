package api

import (
	"bytes"
	"errors"
	"net/http"

	"litepanel/internal/filemgr"
)

// 文件列表缩略图（图片/视频帧/音频专辑封面）。
//
// 拿不到缩略图是正常状态（没装 ffmpeg、音频没封面、不支持的图片格式），
// 回 404 + code=no_thumbnail，前端 <img> onerror 退回类型图标；不能回 500
// 让浏览器控制台刷满错误、也说不清是面板坏了还是这类文件本来就没有图。
func handleFSThumb(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := queryPath(w, r)
		if !ok {
			return
		}
		th, err := svc.Thumb(r.Context(), p)
		if err != nil {
			if errors.Is(err, filemgr.ErrNoThumb) {
				writeError(w, http.StatusNotFound, "no_thumbnail", "该文件没有可用的缩略图")
				return
			}
			writeFSError(w, err)
			return
		}
		w.Header().Set("Content-Type", th.MIME)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		// ServeContent 负责 Content-Length 与 If-Modified-Since/304。
		http.ServeContent(w, r, "", th.ModTime, bytes.NewReader(th.Data))
	}
}
