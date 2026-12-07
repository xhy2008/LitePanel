package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"litepanel/internal/config"
)

func TestFirstLine(t *testing.T) {
	cases := map[string]string{
		"100.64.0.5\n":               "100.64.0.5",
		"  100.64.0.5  \n100.64.0.6": "100.64.0.5",
		"":                           "",
		"single":                     "single",
	}
	for in, want := range cases {
		if got := firstLine(in); got != want {
			t.Errorf("firstLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// 覆盖 -listen 优先于配置；配置为 tailscale 但探测不到时回落 127.0.0.1。
func TestResolveListen(t *testing.T) {
	if got := resolveListen(config.Config{Listen: "10.0.0.1", Port: 9530}, "127.0.0.1:1234"); got != "127.0.0.1:1234" {
		t.Errorf("override 应生效, got %q", got)
	}
	if got := resolveListen(config.Config{Listen: "100.64.0.7", Port: 9530}, ""); got != "100.64.0.7:9530" {
		t.Errorf("显式地址应直接使用, got %q", got)
	}

	old := detectIP
	detectIP = func() string { return "" }
	defer func() { detectIP = old }()

	got := resolveListen(config.Config{Listen: config.ListenAuto, Port: 9530}, "")
	if !strings.HasPrefix(got, "127.0.0.1:") {
		t.Errorf("探测不到 tailscale 时应回落 127.0.0.1, got %q", got)
	}

	detectIP = func() string { return "100.64.1.2" }
	if got := resolveListen(config.Config{Listen: config.ListenAuto, Port: 9530}, ""); got != "100.64.1.2:9530" {
		t.Errorf("应使用探测到的 tailscale 地址, got %q", got)
	}
}

// 服务端必须自己回收空闲长连接。
//
// 不设 IdleTimeout 时 Go 会回落到 ReadTimeout，而 ReadTimeout 是 0
// （不敢设：分块上传的请求体要读几分钟），于是空闲连接永不关闭。浏览器
// 休眠/换网之后手里那条连接就成了黑洞，复用它发出的第一个请求要等内核
// 重传超时才换新连接 —— 表现是"面板放几天，回来点一下要愣很久"。
func TestHTTPServerReapsIdleConnections(t *testing.T) {
	srv := newHTTPServer("127.0.0.1:0", http.NewServeMux())
	if srv.IdleTimeout <= 0 {
		t.Fatal("IdleTimeout 必须设成正数，否则空闲长连接永不回收")
	}
	if srv.IdleTimeout > 5*time.Minute {
		t.Errorf("IdleTimeout=%v 太长：死连接会躺很久", srv.IdleTimeout)
	}
	// 不能顺手把这两个也设上：ReadTimeout 会掐断分块上传的请求体，
	// WriteTimeout 会掐断大文件下载/zip 流。它们的缺席是有意的。
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Errorf("ReadTimeout/WriteTimeout 必须保持 0（会掐断上传/下载），got %v/%v",
			srv.ReadTimeout, srv.WriteTimeout)
	}
	if srv.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout 不能丢：慢速请求头是最省事的 DoS 面")
	}
}
