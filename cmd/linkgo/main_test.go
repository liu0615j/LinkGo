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
		_, _ = w.Write([]byte(`{"state":"disconnected","engine":{"pinnedVersion":"1.14.9"}}`))
	}))
	defer ours.Close()
	if !probeExistingPanel(ours.URL) {
		t.Fatal("应认出已在运行的链行 LinkGo")
	}

	// 别的程序占着端口：不是我们的状态结构。
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hello":"world"}`))
	}))
	defer other.Close()
	if probeExistingPanel(other.URL) {
		t.Fatal("别的程序不应被认成链行 LinkGo")
	}

	// 没人监听。
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	if probeExistingPanel(closedURL) {
		t.Fatal("无人监听不应认成已有实例")
	}
}
