package api

import (
	"errors"
	"net/http"

	"litepanel/internal/filemgr"
)

// 在线预览与文本编辑（文件管理器里的"查看"）。
//
// 分两类传输：
//
//   - 图片/视频走原始字节流（/fs/raw）：浏览器 <img>/<video> 直接消费，
//     必须 inline 且支持 Range（视频拖动进度条依赖 206）。Range 仍交给
//     http.ServeContent，理由与下载端点相同（见 handlers_download.go）。
//   - 文本走 JSON（/fs/text）：前端编辑器需要整份内容 + 元信息，写入是
//     整份覆盖。

func handleFSRaw(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := queryPath(w, r)
		if !ok {
			return
		}
		f, err := svc.Open(r.Context(), p)
		if err != nil {
			writeFSError(w, err)
			return
		}
		defer f.File.Close()
		serveInlineMedia(w, r, f)
	}
}

// handleFSPlay 是在线播放端点：原生格式按原字节流发（Range），浏览器
// 播不了的 AVI/MKV 等由服务端用 ffmpeg 转成 MP4 再按 Range 发。
func handleFSPlay(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := queryPath(w, r)
		if !ok {
			return
		}
		f, err := svc.Play(r.Context(), p)
		if err != nil {
			writeFSError(w, err)
			return
		}
		defer f.File.Close()
		serveInlineMedia(w, r, f)
	}
}

func serveInlineMedia(w http.ResponseWriter, r *http.Request, f filemgr.Opened) {
	w.Header().Set("Content-Disposition", inlineDisposition(f.Name))
	w.Header().Set("Content-Type", downloadContentType(f.MIME))
	// nosniff：阻止浏览器把未知二进制猜成 HTML/脚本执行。
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// sandbox：万一用户直接导航到一个 .html/.svg，脚本也不能以面板源
	// 身份运行（面板无鉴权且同源，同源脚本能调用全部文件接口）。
	w.Header().Set("Content-Security-Policy", "sandbox")
	http.ServeContent(w, r, f.Name, f.ModTime, f.File)
}

func handleFSTextRead(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := queryPath(w, r)
		if !ok {
			return
		}
		tf, err := svc.ReadText(r.Context(), p)
		if err != nil {
			writeFSError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, tf)
	}
}

type fsTextWriteJSON struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// maxTextBody 容纳 JSON 转义后的 2 MiB 文本（控制字符最多可膨胀到 6 倍），
// 再加一点字段开销。真正的内容上限由 filemgr.WriteText 判，这里只防
// 一个超大请求体被整个读进内存。
const maxTextBody = filemgr.MaxTextBytes*6 + 64<<10

func handleFSTextWrite(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxTextBody)
		var in fsTextWriteJSON
		if err := decodeStrict(r, &in); err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeError(w, http.StatusRequestEntityTooLarge, "too_large", "请求体过大")
				return
			}
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if in.Path == "" {
			writeError(w, http.StatusBadRequest, "bad_path", "缺少 path 参数")
			return
		}
		tf, err := svc.WriteText(r.Context(), in.Path, in.Content)
		if err != nil {
			writeFSError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"path": tf.Path, "size": tf.Size, "mtime": tf.MTime,
		})
	}
}
