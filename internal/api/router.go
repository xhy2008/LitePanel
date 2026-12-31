// Package api 组装 HTTP 路由。
package api

import (
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"

	"litepanel/internal/logx"
	"litepanel/internal/store"
	"litepanel/internal/ws"
)

// Deps 是路由依赖（名字是历史遗留：现在没有任何鉴权，只有装配件）。
type Deps struct {
	DB *store.DB
	// Hub 是 WS 推送中专用的 hub；nil 时不挂 /ws。
	Hub *ws.Hub

	// Debug 打开逐请求访问日志（仅 dev 构建默认开启，见 cmd/litepanel）。
	Debug bool
	// LogWriter 是访问日志的去向；nil 则不记。测试注入 bytes.Buffer。
	LogWriter io.Writer
	// Services 为 nil 时服务相关接口返回 501（与 Metrics 同样的取舍：
	// 空实现会让前端以为"一个服务都没有"）。
	Services ServiceSupervisor

	// Metrics 为 nil 时指标接口返回 501（不返回空 200 ————
	// 空壳会被前端渲染成"各项 0%"，看起来像机器空闲）。
	Metrics MetricsSource

	// Term 为 nil 时终端相关接口返回 501。同上一条的理由：返回
	// available:false 会把装配层"没接终端模块"渲染成"你的服务器没装
	// tmux"，把用户支到完全错误的方向去。
	Term TermProber

	// TermSessions 为 nil 时终端会话接口返回 501（同上一条的理由：
	// 200 + 空列表会被渲染成"服务器上没有任何终端会话"）。
	TermSessions TermSessions

	// Files 为 nil 时文件接口返回 501（同 Services/Commands 的取舍：
	// 200 + 空列表会被渲染成"这个目录是空的 / 这台机器没有磁盘"，
	// 而真相是面板没接这个模块 —— 两者要的用户动作完全不同）。
	Files Files
	// Jobs 为 nil 时任务端点 501。与 Files 分成两个字段是有意的：合成一个
	// 接口之后，每加一个任务方法，zip/upload/trash 的替身夹具全都要跟着补
	// —— 编译器实测如此。两个字段在生产里指向同一个 *filemgr.Service，
	// 而各自的测试只提供自己那一个。
	Jobs Jobs

	// Commands 为 nil 时快捷命令接口返回 501（同上：200 + 空列表会被渲染
	// 成"没有任何快捷命令"，把"面板没接这个模块"说成"你还没添加过"）。
	Commands Commands

	// Downloads 为 nil 时下载接口返回 501。这里 501 与"aria2 没起来"的 503
	// 是**两个不同的码**，而且是刻意的：501 说"面板没接这个模块"（装配漏了，
	// 用户做不了什么），503 说"aria2 没装/没起"（用户去装、去启动）。合成一个
	// 码会把用户支到完全错误的方向 —— 他会去 apt install aria2，而面板根本没
	// 往里接。
	Downloads Downloads

	// Settings 为 nil 时设置接口返回 501（与 Services/Files 同一取舍：
	// 200 + 空列表会被前端渲染成"这台机器一个设置项都没有"，而真相是面板
	// 没接这个模块 —— 两者要用户做的事完全不同）。
	Settings SettingsStore
	// SettingsApply 在设置写库成功后把新值推给各子系统热生效（装配层实现）。
	// 它是"设置只存不读"的唯一防线：不接的话保存永远只落库，界面上却显示
	// 已保存 —— 那是本项目明令禁止的失效模式，所以装配层测试必须证明它被接。
	SettingsApply SettingsApply
}

// NewRouter 返回面板根路由。static 为 nil 时不挂载前端（便于 API 测试）。
func NewRouter(static fs.FS, deps Deps) chi.Router {
	r := chi.NewRouter()

	// logx.Enabled 是构建期常量：发布构建里这个分支连同 accessLog、
	// statusWriter 一起被编译器消除（D9/§12.1：零开销，不是运行时判断）。
	// deps.Debug 保留作运行时段位：调试构建里不传 -debug 仍静默。
	if logx.Enabled && deps.Debug && deps.LogWriter != nil {
		r.Use(func(next http.Handler) http.Handler {
			return accessLog(deps.LogWriter, next)
		})
	}

	// 接口一律不鉴权：面板只在内网用（用户明确要求去掉登陆态）。
	// 所以这里不再有登录/改密/会话吊销这些端点，也没有 CSRF 头的要求 ——
	// 没有 cookie 可跨站偷，那个检查原来防的东西整个不存。
	r.Route("/api", func(a chi.Router) {
		ping := func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		}
		a.Get("/ping", ping)
		a.Post("/ping", ping)
		if deps.Services != nil {
			a.Get("/services", handleServicesList(deps))
			a.Post("/services", handleServicesCreate(deps))
			a.Patch("/services/{id}", handleServicesUpdate(deps))
			a.Delete("/services/{id}", handleServicesDelete(deps))
			a.Post("/services/{id}/toggle", handleServiceToggle(deps))
			a.Get("/services/{id}/log", handleServiceLog(deps))
			a.Delete("/services/{id}/log", handleServiceLogClear(deps))
		}
		if deps.Term != nil {
			a.Get("/term/health", handleTermHealth(deps.Term))
		}
		if deps.TermSessions != nil {
			a.Get("/term/sessions", handleTermSessionsList(deps.TermSessions))
			a.Post("/term/sessions", handleTermSessionsCreate(deps.TermSessions))
			a.Patch("/term/sessions/{id}", handleTermSessionsRename(deps.TermSessions))
			a.Delete("/term/sessions/{id}", handleTermSessionsDelete(deps.TermSessions))
			a.Get("/term/sessions/{id}/output", handleTermSessionOutput(deps.TermSessions))
		}
		if deps.Commands != nil {
			a.Get("/commands", handleCommandsList(deps.Commands))
			a.Post("/commands", handleCommandsCreate(deps.Commands))
			// /commands/busy 必须挂在 /commands/{id} 之前抢不到位置？chi 按
			// 静态段优先匹配，这里显式分开写是为了让"路由被 /{id} 吃掉"
			// 这种错在测试里立刻可见（busy 会被解成 id 非数字 → 400）。
			a.Get("/commands/busy", handleCommandsBusy(deps.Commands))
			a.Patch("/commands/{id}", handleCommandsUpdate(deps.Commands))
			a.Delete("/commands/{id}", handleCommandsDelete(deps.Commands))
			a.Post("/commands/{id}/move", handleCommandsMove(deps.Commands))
			a.Post("/commands/{id}/run", handleCommandsRun(deps.Commands))
		}
		if deps.Files != nil {
			a.Get("/fs/list", handleFSList(deps.Files))
			a.Get("/fs/stat", handleFSStat(deps.Files))
			a.Get("/fs/roots", handleFSRoots(deps.Files))
			a.Get("/fs/download", handleFSDownload(deps.Files))
			a.Get("/fs/raw", handleFSRaw(deps.Files))
			a.Get("/fs/play", handleFSPlay(deps.Files))
			a.Get("/fs/hls/playlist", handleFSHLSPlaylist(deps.Files))
			a.Get("/fs/hls/segment", handleFSHLSSegment(deps.Files))
			a.Get("/fs/thumb", handleFSThumb(deps.Files))
			a.Get("/fs/dirsize", handleFSDirSize(deps.Files))
			a.Get("/fs/text", handleFSTextRead(deps.Files))
			a.Put("/fs/text", handleFSTextWrite(deps.Files))
			a.Get("/fs/zip", handleFSZip(deps.Files))
			a.Post("/fs/extract", handleFSExtract(deps.Files))
			a.Post("/fs/mkdir", handleFSMkdir(deps.Files))
			a.Post("/fs/rename", handleFSRename(deps.Files))
			// 回收站。/fs/trash/empty 与 /fs/trash/{id}/restore 段数不同
			// （3 vs 4），chi 不会串（同 /fs/upload/begin 的注意点）。
			a.Get("/fs/trash", handleFSTrashList(deps.Files))
			a.Post("/fs/trash/empty", handleFSTrashEmpty(deps.Files))
			a.Post("/fs/trash/{id}/restore", handleFSTrashRestore(deps.Files))
			a.Delete("/fs/trash/{id}", handleFSTrashPurge(deps.Files))
			// 上传。/fs/upload/begin 与 /fs/upload/{uploadID} 都是 POST/DELETE
			// 的同前缀路径，chi 静态段优先，但顺序写在前头让"begin 被
			// {uploadID} 吃掉"这种错一眼可见（同 /commands/busy 的写法）。
			a.Post("/fs/upload/begin", handleUploadBegin(deps.Files))
			a.Post("/fs/upload", handleUploadChunk(deps.Files))
			a.Get("/fs/upload/{uploadID}/status", handleUploadStatus(deps.Files))
			a.Delete("/fs/upload/{uploadID}", handleUploadAbort(deps.Files))
		}
		// 后台任务队列（设计 709–711）。与 Files 同级而不是套在里面：
		// Jobs 是独立字段，生产里两者同源，但装配上互不承担义务 —— 把
		// /fs/jobs 藏在 Files 的守卫里，会让"只接了任务没接文件"这种
		// 装配状态无法表达（反之亦然）。
		if deps.Jobs != nil {
			// 删除 = 一条 op=delete 的任务。路径保留（M6-T5 前端在用），
			// 实现走队列的理由见 handlers_trash.go 头注。它用的是 deps.Jobs。
			a.Post("/fs/delete", handleFSDelete(deps.Jobs))
			a.Post("/fs/jobs", handleFSJobSubmit(deps.Jobs))
			a.Get("/fs/jobs", handleFSJobList(deps.Jobs))
			a.Delete("/fs/jobs/{id}", handleFSJobCancel(deps.Jobs))
			a.Post("/fs/jobs/{id}/retry", handleFSJobRetry(deps.Jobs))
		}
		// 下载（设计 751–760）。aria2 的 RPC 地址与密钥由 M7-T5 的设置热重载
		// 提供，这里只依赖注入进来的实例；未注入时整套端点 501（见 Deps
		// 的字段注释：为什么不是 503）。
		if deps.Settings != nil {
			a.Get("/settings", handleSettingsGet(deps.Settings))
			a.Put("/settings", handleSettingsPut(deps.Settings, deps.SettingsApply))
		}
		if deps.Downloads != nil {
			dl := deps.Downloads
			a.Get("/dl/health", handleDLHealth(dl))
			a.Get("/dl/summary", handleDLSummary(dl))
			a.Get("/dl/tasks", handleDLTasks(dl))
			a.Post("/dl/tasks", handleDLAdd(dl))
			// /dl/history 必须挂在 /dl/tasks/{gid} 之外：它是集合级的清除，
			// 塞进 {gid} 下面会把 "history" 解成一个 gid。
			a.Delete("/dl/history", handleDLClearHistory(dl))
			a.Post("/dl/tasks/{gid}/pause", handleDLControl(dl, dl.Pause))
			a.Post("/dl/tasks/{gid}/resume", handleDLControl(dl, dl.Resume))
			a.Delete("/dl/tasks/{gid}", handleDLRemove(dl))
		}
		if deps.Metrics != nil {
			a.Get("/metrics/snapshot", handleMetricsSnapshot(deps.Metrics))
		}
		// 兜底：/api 下未实现的路径统一 501（不落 404 让前端当成路由错误）。
		a.Handle("/*", http.HandlerFunc(notImplemented))
	})

	// 事件接线（supervisor -> hub）只在 cmd/litepanel 的 wireServices 里做一次。
	// 这里再写一遍会让"接没接线"有两个主人：实测删掉 wireServices 里的
	// OnEvent，接线测试照过 —— 两个主人互相掩盖了漏接。与 wireMetrics 同规。
	if deps.Hub != nil {
		r.Handle("/ws", deps.Hub.Handler())
	}

	if static != nil {
		fileServer := http.FileServerFS(static)
		r.Handle("/*", spaHandler(static, fileServer))
	}
	return r
}

func notImplemented(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotImplemented, "not_implemented", "该接口尚未实现："+r.URL.Path)
}

// looksLikeAsset 以「最后一段是否含扩展名」判断。用启发式而非白名单目录，
// 是为了让同类问题不会换个目录名就复现。
func looksLikeAsset(p string) bool {
	i := strings.LastIndexByte(p, '/')
	return strings.IndexByte(p[i+1:], '.') > 0
}

// spaHandler 命中不到真实文件时返回 index.html，让前端路由接管。
func spaHandler(static fs.FS, fileServer http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p := strings.TrimPrefix(path.Clean("/"+req.URL.Path), "/")
		if p != "" && p != "index.html" {
			if f, err := static.Open(p); err == nil {
				_ = f.Close()
				// 构建产物是内容哈希命名的（app-3f2a1c.js），换一个字节就
				// 换一个名字 —— 它们可以永久缓存。不设这个头时，go:embed
				// 的文件 ModTime 是零值，http.FileServer 既不发 Last-Modified
				// 也不发 ETag，浏览器只能每次整份重下：面板放几天、标签被
				// 浏览器回收后再回来，第一步就是重新拉几百 KB 的 JS/CSS，
				// 然后才轮到你点的那一下。
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				fileServer.ServeHTTP(w, req)
				return
			}
			// 命中不到、且看起来是静态资源（带扩展名）→ 必须 404。
			// 绝不能回 index.html：那等于把资源缺失伪装成 200 成功，
			// 浏览器会因 MIME 不符拒绝把 HTML 当 ES module 执行，
			// 表现为白屏且不抛任何异常，前端错误捕获完全看不到。
			// 典型触发：重新构建后 hash 变化，而浏览器还在用缓存的旧 index.html。
			if looksLikeAsset(p) {
				http.NotFound(w, req)
				return
			}
		}
		index, err := fs.ReadFile(static, "index.html")
		if err != nil {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// index.html **不能**缓存：它是"资源文件名"的唯一来源。缓存住它，
		// 升级之后浏览器会一直加载已删除的旧 hash 资源（server 回 404），
		// 表现是升级完白屏 —— 那正是下面 looksLikeAsset 那条注释在防的事。
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}
