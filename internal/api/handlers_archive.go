package api

import (
	"net/http"
	"strings"
)

// handleFSExtract 处理 POST /api/fs/extract {path,dst}。
//
// 路径校验、zip-slip 防护、同名不覆盖都在 filemgr.Extract 内完成；
// 这里只负责解析请求和把领域错误翻成状态码。解压缩是同步请求（对话框
// 里等结果），完成后由前端刷新当前目录。
func handleFSExtract(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Path string `json:"path"`
			Dst  string `json:"dst"`
		}
		if err := decodeStrict(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if strings.TrimSpace(in.Path) == "" {
			writeError(w, http.StatusBadRequest, "bad_path", "缺少 path 参数")
			return
		}
		if strings.TrimSpace(in.Dst) == "" {
			writeError(w, http.StatusBadRequest, "bad_path", "缺少解压输出目录")
			return
		}
		res, err := svc.Extract(r.Context(), in.Path, in.Dst)
		if err != nil {
			writeFSError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"files": res.Files,
			"bytes": res.Bytes,
		})
	}
}
