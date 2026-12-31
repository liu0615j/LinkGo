package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBrowserCommand(t *testing.T) {
	url := "http://127.0.0.1:18767"
	name, args, ok := browserCommand("windows", url)
	if !ok || name != "rundll32" || len(args) != 2 || args[1] != url {
		t.Fatalf("windows 打开浏览器命令不对: %q %v %v", name, args, ok)
	}
	for _, goos := range []string{"darwin", "linux"} {
		name, args, ok = browserCommand(goos, url)
		if !ok || name == "" || len(args) != 1 || args[0] != url {
			t.Fatalf("%s 打开浏览器命令不对: %q %v %v", goos, name, args, ok)
		}
	}
	if _, _, ok := browserCommand("plan9", url); ok {
		t.Fatal("不支持的平台应返回 ok=false")
	}
}

func TestProbeExistingPanel(t *testing.T) {
	// 像链行 LinkGo 的状态接口。
	ours := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":"disconnected","version":"0.1.23","engine":{"pinnedVersion":"1.14.9"}}`))
	}))
	defer ours.Close()
	if v, ok := probeExistingPanel(ours.URL); !ok || v != "0.1.23" {
		t.Fatalf("应认出已在运行的链行 LinkGo 0.1.23, got %q %v", v, ok)
	}

	// 别的程序占着端口：不是我们的状态结构。
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hello":"world"}`))
	}))
	defer other.Close()
	if _, ok := probeExistingPanel(other.URL); ok {
		t.Fatal("别的程序不应被认成链行 LinkGo")
	}

	// 没人监听。
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	if _, ok := probeExistingPanel(closedURL); ok {
		t.Fatal("无人监听不应认成已有实例")
	}
}

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.23", "0.1.24", -1},
		{"0.1.24", "0.1.24", 0},
		{"0.1.25", "0.1.24", 1},
		{"", "0.1.24", -1},
		{"1.0", "0.9.9", 1},
	}
	for _, c := range cases {
		if got := compareVersion(c.a, c.b); got != c.want {
			t.Fatalf("compareVersion(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestRequestShowExistingPanel(t *testing.T) {
	shown := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/window/show" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		shown = true
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	if !requestShowExistingPanel(srv.URL) || !shown {
		t.Fatal("应 POST /api/window/show 唤回独立窗口")
	}
	// 旧版没有这个接口（404）时返回 false，走接管询问，不假装已唤回。
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	if requestShowExistingPanel(old.URL) {
		t.Fatal("旧版无唤回接口时应返回 false")
	}
}
