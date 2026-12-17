package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"litepanel/internal/api"
	"litepanel/internal/store"
)

// pwEnv 是一套"真路由 + 真 DB"的测试底座。名字是历史遗留（曾有密码流程）。
type pwEnv struct {
	t      *testing.T
	db     *store.DB
	srv    *httptest.Server
	client *http.Client
}

func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// newPWEnvWith 允许调用方往 AuthDeps 里追加依赖（如 Metrics）。
// 所有测试都走同一份真实 AuthDeps 装配，免得测试桩与真实装配漂移。
func newPWEnvWith(t *testing.T, mutate func(*api.AuthDeps)) *pwEnv {
	t.Helper()
	db := openDB(t)
	deps := api.AuthDeps{DB: db}
	if mutate != nil {
		mutate(&deps)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewRouter(nil, deps))
	t.Cleanup(srv.Close)
	return &pwEnv{t: t, db: db, srv: srv, client: &http.Client{Jar: jar}}
}

func (e *pwEnv) do(method, path, body string) (int, map[string]any) {
	e.t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rdr)
	if err != nil {
		e.t.Fatal(err)
	}
	if method != "GET" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}
