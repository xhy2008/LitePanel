package api

import "net/http"

// handleFSDirSize 处理 GET /api/fs/dirsize?path= → {size}。
// 大小由领域层调用 du 统计；这里只做参数校验与错误映射。
func handleFSDirSize(svc Files) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := queryPath(w, r)
		if !ok {
			return
		}
		size, err := svc.DirSize(r.Context(), p)
		if err != nil {
			writeFSError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"size": size})
	}
}
