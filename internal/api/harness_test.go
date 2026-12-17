package api_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"litepanel/internal/api"
	"litepanel/internal/store"
)

type harness struct {
	t       *testing.T
	handler http.Handler
	// deps 留着：有的测试要在装配后改它再重建路由（少见），
	// 更重要的是让 newHarnessWith 的回调产物有处可查。
	deps *api.AuthDeps
}

// newHarness 装配一套共享的路由底座（db + 路由）。
func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, nil)
}

// newHarnessWith 是可参数化装配：模块 Deps（Services/Files/...）由各测试
// 自己塞进来。之所以是"改 deps 的回调"而不是一堆 newHarnessXxx 变体：
// 每加一个模块就多一个变体，而底座那 20 行装配会被复制粘贴 N 份 ——
// 改一处忘另一处的代价是"某个模块的测试在假底座上跑"，那种测试照样绿。
func newHarnessWith(t *testing.T, mutate func(*api.AuthDeps)) *harness {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	deps := api.AuthDeps{DB: db}
	if mutate != nil {
		mutate(&deps)
	}
	h := &harness{t: t, deps: &deps}
	h.handler = api.NewRouter(nil, deps)
	return h
}

// do 发一个请求。没有鉴权后 withCookie / xrw 在实现里已无作用，但签名保留
// 着（大量测试按它描述场景）；remoteIP 仍用来体现"来自哪台机器"。
func (h *harness) do(method, path string, withCookie bool, xrw, body, remoteIP string) *http.Response {
	h.t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if remoteIP != "" {
		req.RemoteAddr = remoteIP + ":1234"
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	return w.Result()
}

func (h *harness) get(path string) *http.Response {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	return w.Result()
}
