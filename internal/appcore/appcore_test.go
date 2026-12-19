package appcore

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// 全假数据：example.com 节点，不含任何真实订阅/凭据。
const fakeNodes = "trojan://fake-password@a.example.com:443?sni=a.example.com#假节点A\n" +
	"vless://00000000-0000-4000-8000-000000000001@b.example.com:443?security=tls&type=xhttp&sni=b.example.com#假节点XHTTP\n"

type fakeProxy struct {
	mu       sync.Mutex
	applied  string
	restored bool
}

func (f *fakeProxy) Supported() bool { return true }
func (f *fakeProxy) Apply(addr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied = addr
	f.restored = false
	return nil
}
func (f *fakeProxy) Restore() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored = true
	return nil
}
func (f *fakeProxy) appliedAddr() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.applied
}
func (f *fakeProxy) isRestored() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.restored
}

func newTestCore(t *testing.T, opts Options) *Core {
	t.Helper()
	if opts.DataDir == "" {
		opts.DataDir = t.TempDir()
	}
	if opts.SystemProxy == nil {
		opts.SystemProxy = &fakeProxy{}
	}
	c, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Shutdown)
	return c
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestEmptyStatus(t *testing.T) {
	c := newTestCore(t, Options{})
	st := c.Status()
	if st.State != StateDisconnected || st.StateText != "未连接" {
		t.Fatalf("空状态不对: %+v", st)
	}
	if st.Profile != nil || len(st.Nodes) != 0 {
		t.Fatalf("空状态不应有 profile/节点: %+v", st)
	}
	if st.TUN.Supported {
		t.Fatal("TUN 本阶段必须明示不支持")
	}
	if err := c.Connect(); err == nil || !strings.Contains(err.Error(), "还没有节点") {
		t.Fatalf("无节点连接应报中文错误, got %v", err)
	}
}

func TestImportTextSkipCountsAndSelect(t *testing.T) {
	c := newTestCore(t, Options{})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if len(st.Nodes) != 2 {
		t.Fatalf("应有 2 个节点: %+v", st.Nodes)
	}
	if st.SkippedCount != 1 || st.SkipCounts["xhttp"] != 1 {
		t.Fatalf("XHTTP 应跳过计数 1: skipped=%d counts=%v", st.SkippedCount, st.SkipCounts)
	}
	usable := 0
	var tag string
	for _, n := range st.Nodes {
		if n.Usable {
			usable++
			tag = n.Tag
		} else if n.SkipReason == "" {
			t.Fatalf("跳过节点应有中文原因: %+v", n)
		}
	}
	if usable != 1 {
		t.Fatalf("可用节点应为 1, got %d", usable)
	}
	if err := c.SelectNode(tag); err != nil {
		t.Fatal(err)
	}
	if err := c.SelectNode("不存在的tag"); err == nil {
		t.Fatal("选不存在节点应报错")
	}
	if err := c.SetMode("global"); err != nil {
		t.Fatal(err)
	}
	if c.Status().Mode != "global" {
		t.Fatal("模式切换未生效")
	}
	if err := c.SetMode("乱填"); err == nil {
		t.Fatal("非法模式应报错")
	}
	if err := c.SetShare(true); err != nil {
		t.Fatal(err)
	}
	if !c.Status().Share {
		t.Fatal("共享开关未生效")
	}
	// 状态接口不许带凭据。
	blob, _ := json.Marshal(c.Status())
	if strings.Contains(string(blob), "fake-password") {
		t.Fatal("状态里泄漏了节点密码")
	}
}

func TestImportSubscriptionFakeServer(t *testing.T) {
	body := base64.StdEncoding.EncodeToString([]byte(fakeNodes))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCore(t, Options{})
	url := srv.URL + "/sub?token=secret-token-xyz"
	if err := c.ImportURL(t.Context(), url); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.Profile == nil || st.Profile.NodeCount != 2 || !st.Profile.HasSubscription {
		t.Fatalf("订阅导入状态不对: %+v", st.Profile)
	}
	blob, _ := json.Marshal(st)
	if strings.Contains(string(blob), "secret-token-xyz") {
		t.Fatal("状态里泄漏了订阅 URL token")
	}
	for _, line := range c.Logs() {
		if strings.Contains(line, "secret-token-xyz") || strings.Contains(line, "fake-password") {
			t.Fatalf("日志泄漏凭据: %s", line)
		}
	}
}

func TestPersistence0600(t *testing.T) {
	dir := t.TempDir()
	c := newTestCore(t, Options{DataDir: dir})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.SetMode("direct"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("state.json 权限应为 0600, got %o", fi.Mode().Perm())
		}
	}
	c2 := newTestCore(t, Options{DataDir: dir})
	st := c2.Status()
	if len(st.Nodes) != 2 || st.Mode != "direct" {
		t.Fatalf("重启后应恢复节点与模式: nodes=%d mode=%s", len(st.Nodes), st.Mode)
	}
}

// writeStubEngine 写一个冒充 sing-box 的脚本：check 直接成功，
// run 时在 LINKGO_MIXED_PORT 上监听。exitAfter>0 时监听后自行退出（模拟意外退出）。
func writeStubEngine(t *testing.T, exitAfter string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("stub 脚本只在非 Windows 测试环境跑")
	}
	script := `#!/bin/sh
if [ "$1" = "check" ]; then exit 0; fi
exec python3 -c "
import os, socket, time, sys
port = int(os.environ['LINKGO_MIXED_PORT'])
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(('127.0.0.1', port))
s.listen(5)
print('stub listening', flush=True)
exit_after = float(os.environ.get('STUB_EXIT_AFTER', '0'))
start = time.time()
s.settimeout(0.2)
while True:
    if exit_after and time.time() - start > exit_after:
        sys.exit(3)
    try:
        conn, _ = s.accept()
        conn.close()
    except socket.timeout:
        pass
"
`
	path := filepath.Join(t.TempDir(), "sing-box-stub")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if exitAfter != "" {
		t.Setenv("STUB_EXIT_AFTER", exitAfter)
	}
	return path
}

func TestEngineStubLifecycle(t *testing.T) {
	proxy := &fakeProxy{}
	port := freePort(t)
	c := newTestCore(t, Options{
		EnginePath:      writeStubEngine(t, ""),
		MixedPort:       port,
		DisableRuleSets: true,
		SystemProxy:     proxy,
	})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if st.State != StateConnected {
		t.Fatalf("应已连接: %+v", st)
	}
	if proxy.appliedAddr() != fmt.Sprintf("127.0.0.1:%d", port) {
		t.Fatalf("系统代理应指向 mixed 端口, got %q", proxy.appliedAddr())
	}
	// mixed 端口确实在监听。
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatalf("mixed 端口没监听: %v", err)
	}
	_ = conn.Close()

	// 连接中切模式应重启引擎并保持已连接。
	if err := c.SetMode("global"); err != nil {
		t.Fatal(err)
	}
	if c.Status().State != StateConnected {
		t.Fatalf("切模式后应仍已连接: %+v", c.Status())
	}

	if err := c.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if c.Status().State != StateDisconnected {
		t.Fatal("断开后状态不对")
	}
	if !proxy.isRestored() {
		t.Fatal("断开后应恢复系统代理")
	}
}

func TestEngineUnexpectedExitFailsHonestly(t *testing.T) {
	proxy := &fakeProxy{}
	c := newTestCore(t, Options{
		EnginePath:      writeStubEngine(t, "0.6"),
		MixedPort:       freePort(t),
		DisableRuleSets: true,
		SystemProxy:     proxy,
	})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c.Status().State == StateFailed {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	st := c.Status()
	if st.State != StateFailed || !strings.Contains(st.Reason, "意外退出") {
		t.Fatalf("引擎意外退出应如实失败: %+v", st)
	}
	if !proxy.isRestored() {
		t.Fatal("引擎意外退出后应恢复系统代理")
	}
}

func TestConnectWithoutEngine(t *testing.T) {
	t.Setenv("LINKGO_SINGBOX_PATH", filepath.Join(t.TempDir(), "不存在"))
	c := newTestCore(t, Options{EnginePath: filepath.Join(t.TempDir(), "也不存在")})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	// PATH 里若恰好有 sing-box 则跳过（本机验证时可能装了）。
	if c.FindEngine() != "" {
		t.Skip("本机能找到 sing-box，跳过无引擎用例")
	}
	err := c.Connect()
	if err == nil || !strings.Contains(err.Error(), "找不到 sing-box") {
		t.Fatalf("无引擎应报中文原因, got %v", err)
	}
	if c.Status().State != StateFailed {
		t.Fatal("无引擎连接失败后状态应为 failed")
	}
}

func TestHandlerAPI(t *testing.T) {
	c := newTestCore(t, Options{})
	srv := httptest.NewServer(c.Handler([]byte("<html>panel</html>")))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(st.Nodes) != 0 {
		t.Fatal("空状态节点应为 0")
	}

	body := strings.NewReader(`{"text":` + jsonString(fakeNodes) + `}`)
	resp, err = http.Post(srv.URL+"/api/import", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("导入应 200, got %d", resp.StatusCode)
	}
	_ = json.NewDecoder(resp.Body).Decode(&st)
	_ = resp.Body.Close()
	if len(st.Nodes) != 2 || st.SkippedCount != 1 {
		t.Fatalf("导入后状态不对: nodes=%d skipped=%d", len(st.Nodes), st.SkippedCount)
	}

	resp, err = http.Post(srv.URL+"/api/mode", "application/json", strings.NewReader(`{"mode":"global"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&st)
	_ = resp.Body.Close()
	if st.Mode != "global" {
		t.Fatal("API 切模式未生效")
	}

	// 错误请求返回 {error, status}。
	resp, err = http.Post(srv.URL+"/api/import", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("空导入应 400, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
