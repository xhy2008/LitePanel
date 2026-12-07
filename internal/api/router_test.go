package api_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litepanel/internal/api"
	"litepanel/internal/webdist"
)

// M1-T1 验收：GET / 返回 200，且响应体包含 Vite 入口的挂载点。
func TestEmbedServesIndexHTML(t *testing.T) {
	sub, err := webdist.Dist()
	if err != nil {
		t.Fatalf("webdist.Dist: %v", err)
	}
	r := api.NewRouter(sub, api.AuthDeps{})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<div id="app">`) {
		t.Fatalf("响应体应包含 <div id=\"app\">，实际：%s", body)
	}
}

// SPA 兜底不得把「资源缺失」伪装成「成功」。
// 真实事故场景：重新构建后 hash 变了，浏览器缓存里旧 index.html 仍引用
// 旧 hash 的 JS；兜底返回 200 + HTML，浏览器因 MIME 不符拒绝当模块执行
// —— 结果是白屏且不抛异常，前端任何错误捕获都看不到。
func TestMissingAssetReturns404NotIndexHTML(t *testing.T) {
	sub, err := webdist.Dist()
	if err != nil {
		t.Fatalf("webdist.Dist: %v", err)
	}
	r := api.NewRouter(sub, api.AuthDeps{})

	req := httptest.NewRequest(http.MethodGet, "/assets/index-deadbeef.js", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("缺失的静态资源应 404, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

// 但前端路由（/term、/settings…）必须继续回 index.html + 200，
// 否则刷新子页面就变成 404。
func TestFrontendRouteStillFallsBackToIndex(t *testing.T) {
	sub, err := webdist.Dist()
	if err != nil {
		t.Fatalf("webdist.Dist: %v", err)
	}
	r := api.NewRouter(sub, api.AuthDeps{})

	for _, p := range []string{"/", "/term", "/files", "/settings"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s 应 200, got %d", p, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `<div id="app">`) {
			t.Errorf("%s 应返回 index.html", p)
		}
	}
}

// 静态资源要能被浏览器长期缓存，index.html 必须每次校验。
//
// 起因：面板挂着几天、标签页被浏览器回收后重新加载，第一步就是重新拉
// 几百 KB 的 JS/CSS —— 因为 go:embed 的文件 ModTime 是零值，
// http.FileServer 既不发 Last-Modified 也不发 ETag，浏览器手里没有任何
// 凭据可用。构建产物是内容哈希命名的，本来就可以永久缓存。
//
// 而 index.html 恰恰相反：它是"这一版资源叫哪几个名字"的唯一来源。
// 缓存住它，升级后浏览器会去拉已经删掉的旧 hash（404）→ 白屏。
func TestStaticAssetCaching(t *testing.T) {
	sub, err := webdist.Dist()
	if err != nil {
		t.Fatalf("webdist.Dist: %v", err)
	}
	r := api.NewRouter(sub, api.AuthDeps{})

	// 找一个真实存在的构建产物
	ents, err := fs.ReadDir(sub, "assets")
	if err != nil || len(ents) == 0 {
		t.Fatalf("构建产物里没有 assets/: %v", err)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/"+ents[0].Name(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("资产应 200, got %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("哈希命名的资产应可永久缓存, Cache-Control=%q", cc)
	}

	for _, p := range []string{"/", "/files"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
			t.Errorf("%s 是入口 HTML，必须每次校验, Cache-Control=%q", p, cc)
		}
	}
}

// 判断依据是「像不像静态资源」，不是目录名：
// 带扩展名的路径一律不回 index.html，避免同类问题换目录复现。
func TestExtensionBearingUnknownPathIs404(t *testing.T) {
	sub, err := webdist.Dist()
	if err != nil {
		t.Fatalf("webdist.Dist: %v", err)
	}
	r := api.NewRouter(sub, api.AuthDeps{})

	for _, p := range []string{"/favicon.ico", "/missing.css", "/nested/deep.js"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s 应 404, got %d", p, rec.Code)
		}
	}
}
