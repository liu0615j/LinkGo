package appcore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestQuitNotWiredIsHonest(t *testing.T) {
	c := newTestCore(t, Options{})
	srv := httptest.NewServer(c.Handler([]byte("<html>panel</html>")))
	defer srv.Close()

	if c.Status().CanQuit {
		t.Fatal("没给 QuitFunc 时 CanQuit 应为 false")
	}
	if c.Status().Version != "0.1.21" || !strings.Contains(c.Status().VersionNote, "试用版") {
		t.Fatalf("状态应明示 0.1.21 试用版, got %q %q", c.Status().Version, c.Status().VersionNote)
	}
	resp, err := http.Post(srv.URL+"/api/quit", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("退出未接入应 400 明示, got %d", resp.StatusCode)
	}
}

func TestQuitMethodAndLoopbackOnly(t *testing.T) {
	called := make(chan struct{}, 1)
	c := newTestCore(t, Options{QuitFunc: func() { called <- struct{}{} }})
	handler := c.Handler([]byte("<html>panel</html>"))

	// GET 不许退出（防预取/误点链接）。
	req := httptest.NewRequest(http.MethodGet, "/api/quit", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/quit 应 405, got %d", rec.Code)
	}

	// 非回环来源不许退出。
	req = httptest.NewRequest(http.MethodPost, "/api/quit", strings.NewReader(`{}`))
	req.RemoteAddr = "203.0.113.9:12345"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("非回环 /api/quit 应 403, got %d", rec.Code)
	}
	select {
	case <-called:
		t.Fatal("被拒的退出请求不应触发 QuitFunc")
	default:
	}
}

func TestQuitWhileConnectedRestoresProxyAndStopsEngine(t *testing.T) {
	proxy := &fakeProxy{}
	port := freePort(t)
	var once sync.Once
	quitCalled := make(chan struct{})
	c := newTestCore(t, Options{
		EnginePath:      writeStubEngine(t, ""),
		MixedPort:       port,
		DisableRuleSets: true,
		SystemProxy:     proxy,
		QuitFunc:        func() { once.Do(func() { close(quitCalled) }) },
	})
	if !c.Status().CanQuit {
		t.Fatal("给了 QuitFunc 时 CanQuit 应为 true")
	}
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	if proxy.appliedAddr() == "" || proxy.isRestored() {
		t.Fatalf("连接后系统代理应已接管, applied=%q restored=%v", proxy.appliedAddr(), proxy.isRestored())
	}

	srv := httptest.NewServer(c.Handler([]byte("<html>panel</html>")))
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/api/quit", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || body["ok"] != true {
		t.Fatalf("退出应 200 ok, got %d %v", resp.StatusCode, body)
	}

	select {
	case <-quitCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("退出后应调用 QuitFunc 关服务")
	}
	if c.Status().State != StateDisconnected {
		t.Fatalf("退出后应已断开, got %s", c.Status().State)
	}
	if !proxy.isRestored() {
		t.Fatal("退出时应恢复系统代理")
	}
}
