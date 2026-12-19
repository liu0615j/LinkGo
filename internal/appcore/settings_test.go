package appcore

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeAutoStart struct {
	mu        sync.Mutex
	supported bool
	enabled   bool
	calls     []bool
	err       error
}

func (f *fakeAutoStart) Supported() bool { return f.supported }
func (f *fakeAutoStart) Set(enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, enabled)
	if f.err != nil {
		return f.err
	}
	f.enabled = enabled
	return nil
}

func stubCore(t *testing.T, opts Options) *Core {
	t.Helper()
	if opts.EnginePath == "" {
		opts.EnginePath = writeStubEngine(t, "")
	}
	if opts.MixedPort == 0 {
		opts.MixedPort = freePort(t)
	}
	opts.DisableRuleSets = true
	c := newTestCore(t, opts)
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	return c
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等超时：%s", what)
}

func readStateShare(t *testing.T, dir string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ps persistedState
	if err := json.Unmarshal(data, &ps); err != nil {
		t.Fatal(err)
	}
	return ps.Share
}

// 连接中开/关代理共享：重启引擎后开关、落盘、引擎配置三者一致。
func TestShareToggleWhileConnected(t *testing.T) {
	dir := t.TempDir()
	c := stubCore(t, Options{DataDir: dir})
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	if err := c.SetShare(true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "开共享后台重启完成", func() bool {
		cfg, _ := os.ReadFile(filepath.Join(dir, "sing-box.json"))
		return c.Status().State == StateConnected && strings.Contains(string(cfg), "lan-in")
	})
	if !c.Status().Share || c.Status().State != StateConnected {
		t.Fatalf("开共享后应已连接且 share=true: %+v", c.Status())
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "sing-box.json"))
	if !strings.Contains(string(cfg), "lan-in") {
		t.Fatal("开共享后引擎配置应有 lan-in 入站")
	}
	if err := c.SetShare(false); err != nil {
		t.Fatal(err)
	}
	// 铁律：响应立刻回来且开关已保存为关，不等后台重启。
	if c.Status().Share || readStateShare(t, dir) {
		t.Fatal("关共享应立刻保存为 false")
	}
	waitFor(t, "关共享后台重启完成", func() bool {
		cfg, _ := os.ReadFile(filepath.Join(dir, "sing-box.json"))
		return c.Status().State == StateConnected && !strings.Contains(string(cfg), "lan-in")
	})
	if c.Status().Share || c.Status().State != StateConnected {
		t.Fatalf("关共享后应已连接且 share=false: %+v", c.Status())
	}
	cfg, _ = os.ReadFile(filepath.Join(dir, "sing-box.json"))
	if strings.Contains(string(cfg), "lan-in") {
		t.Fatal("关共享后引擎配置不应再有 lan-in 入站")
	}
	if readStateShare(t, dir) {
		t.Fatal("落盘 share 应为 false")
	}
}

// 重启进行中连点开关（开完马上关）：请求排队，最终以最后一次为准，
// 不丢请求、不回弹。2026-12-18 真机「代理共享关不掉」回归。
func TestShareToggleQueuedDuringRestart(t *testing.T) {
	dir := t.TempDir()
	c := stubCore(t, Options{DataDir: dir})
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		errs[0] = c.SetShare(true)
	}()
	// 稍等让第一个请求先拿到 opMu 进入重启，再发关闭请求排队。
	time.Sleep(100 * time.Millisecond)
	errs[1] = c.SetShare(false)
	wg.Wait()
	waitFor(t, "连点后后台重启收敛", func() bool {
		cfg, _ := os.ReadFile(filepath.Join(dir, "sing-box.json"))
		return c.Status().State == StateConnected && !strings.Contains(string(cfg), "lan-in")
	})
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("两次切换都不应报错: %v %v", errs[0], errs[1])
	}
	if c.Status().Share {
		t.Fatal("最后一次是关闭，share 应为 false")
	}
	if c.Status().State != StateConnected {
		t.Fatalf("应仍已连接: %+v", c.Status())
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "sing-box.json"))
	if strings.Contains(string(cfg), "lan-in") {
		t.Fatal("最终引擎配置不应有 lan-in 入站")
	}
	if readStateShare(t, dir) {
		t.Fatal("落盘 share 应为 false")
	}
}

// 重启引擎失败时共享设置仍如实保存，错误里说明，不回弹旧值。
func TestShareRestartFailureKeepsSavedValue(t *testing.T) {
	dir := t.TempDir()
	c := stubCore(t, Options{DataDir: dir})
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	// 模拟引擎在重启时起不来。
	c.opts.EnginePath = filepath.Join(t.TempDir(), "不存在的引擎")
	// 铁律：先保存立刻响应（不报错），后台重启失败写 note 明示。
	if err := c.SetShare(true); err != nil {
		t.Fatalf("开关请求应立刻成功响应, got %v", err)
	}
	waitFor(t, "后台重启失败 note", func() bool {
		return strings.Contains(c.Status().Note, "重新连接失败")
	})
	if !c.Status().Share {
		t.Fatal("重启失败后 share 仍应为已保存的 true，不回弹")
	}
	if !readStateShare(t, dir) {
		t.Fatal("落盘 share 应为 true")
	}
	if c.Status().State != StateFailed {
		t.Fatalf("重启失败应如实 failed: %+v", c.Status())
	}
	if !strings.Contains(c.Status().Note, "开关不会回弹") {
		t.Fatalf("note 应明示开关不回弹: %q", c.Status().Note)
	}
	// 失败状态下关共享：只保存，不重启，应成功关掉。
	if err := c.SetShare(false); err != nil {
		t.Fatal(err)
	}
	if c.Status().Share || readStateShare(t, dir) {
		t.Fatal("关共享应保存为 false")
	}
}

// 三个设置开关：默认全关、落盘、开机自启走 setter、失败不假开。
func TestSettingsPersistAndAutoStart(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeAutoStart{supported: true}
	c := newTestCore(t, Options{DataDir: dir, AutoStart: fake})
	st := c.Status()
	if st.AutoStart || st.AutoConnect || st.AutoReconnect {
		t.Fatalf("三个开关默认应全关: %+v", st)
	}
	for _, key := range []string{SettingAutoStart, SettingAutoConnect, SettingAutoReconnect} {
		if err := c.SetSetting(key, true); err != nil {
			t.Fatalf("%s 打开失败: %v", key, err)
		}
	}
	st = c.Status()
	if !st.AutoStart || !st.AutoConnect || !st.AutoReconnect || !st.AutoStartSupported {
		t.Fatalf("三个开关应都开: %+v", st)
	}
	waitFor(t, "开机自启后台写 setter", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.enabled
	})
	// 重建 Core 应从落盘恢复，并刷新自启路径。
	fake2 := &fakeAutoStart{supported: true}
	c2 := newTestCore(t, Options{DataDir: dir, AutoStart: fake2})
	st = c2.Status()
	if !st.AutoStart || !st.AutoConnect || !st.AutoReconnect {
		t.Fatalf("重建后开关应恢复: %+v", st)
	}
	if len(fake2.calls) == 0 || !fake2.calls[0] {
		t.Fatal("启动时应刷新开机自启路径")
	}
	// setter 失败：开关先保存立刻响应、不回弹，note 明示失败。
	fake2.err = fmt.Errorf("注册表写失败（假）")
	if err := c2.SetSetting(SettingAutoStart, false); err != nil {
		t.Fatalf("关自启应立刻成功响应, got %v", err)
	}
	if c2.Status().AutoStart {
		t.Fatal("关自启应立刻保存为关")
	}
	waitFor(t, "自启写注册表失败 note", func() bool {
		return strings.Contains(c2.Status().Note, "写注册表失败")
	})
	if err := c2.SetSetting("不存在的键", true); err == nil {
		t.Fatal("不认识的设置键应报错")
	}
	// 不支持平台明示。
	c3 := newTestCore(t, Options{AutoStart: &fakeAutoStart{supported: false}})
	if err := c3.SetSetting(SettingAutoStart, true); err == nil ||
		!strings.Contains(err.Error(), "Windows") {
		t.Fatalf("不支持平台应明示, got %v", err)
	}
}

// 自动连接：开着且有节点时启动自动连；没节点明示跳过不报错。
func TestAutoConnectOnStartup(t *testing.T) {
	dir := t.TempDir()
	c := stubCore(t, Options{DataDir: dir})
	if err := c.SetSetting(SettingAutoConnect, true); err != nil {
		t.Fatal(err)
	}
	// 新实例模拟程序重启（同一数据目录、同一 stub 引擎端口另取）。
	c2 := newTestCore(t, Options{
		DataDir:         dir,
		EnginePath:      c.opts.EnginePath,
		MixedPort:       freePort(t),
		DisableRuleSets: true,
	})
	c2.AutoConnectOnStartup()
	if c2.Status().State != StateConnected {
		t.Fatalf("自动连接后应已连接: %+v", c2.Status())
	}
	// 没导入节点：跳过，不假绿。
	c3 := newTestCore(t, Options{DisableRuleSets: true})
	if err := c3.SetSetting(SettingAutoConnect, true); err != nil {
		t.Fatal(err)
	}
	c3.AutoConnectOnStartup()
	if c3.Status().State == StateConnected {
		t.Fatal("没节点不应假装连接")
	}
	// 没开自动连接：不连。
	c4 := stubCore(t, Options{})
	c4.AutoConnectOnStartup()
	if c4.Status().State == StateConnected {
		t.Fatal("自动连接没开不应自动连")
	}
}

// 断开自动重连：引擎意外退出后自动重连，上限 3 次后停下如实失败。
func TestAutoReconnectCapsAtThree(t *testing.T) {
	c := newTestCore(t, Options{
		EnginePath:      writeStubEngine(t, "0.5"),
		MixedPort:       freePort(t),
		DisableRuleSets: true,
		ReconnectDelays: []time.Duration{50 * time.Millisecond},
	})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSetting(SettingAutoReconnect, true); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	// stub 每 0.5 秒自杀：应看到重连日志，最终 3 次用完停下。
	deadline := time.Now().Add(20 * time.Second)
	sawReconnect := false
	for time.Now().Before(deadline) {
		for _, line := range c.Logs() {
			if strings.Contains(line, "自动重连第") {
				sawReconnect = true
			}
		}
		st := c.Status()
		if sawReconnect && st.State == StateFailed &&
			strings.Contains(st.Note, "自动重连 3 次都没成功") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("应自动重连且 3 次后停下: state=%s note=%q logs=%v",
		c.Status().State, c.Status().Note, c.Logs())
}

// 设置接口：POST /api/settings 与 /api/share 都通，状态带开关字段。
func TestHandlerSettingsAndShare(t *testing.T) {
	c := newTestCore(t, Options{AutoStart: &fakeAutoStart{supported: true}})
	srv := httptest.NewServer(c.Handler([]byte("<html>panel</html>")))
	defer srv.Close()

	post := func(path, body string) Status {
		t.Helper()
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s 应 200, got %d", path, resp.StatusCode)
		}
		var st Status
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := post("/api/settings", `{"key":"autoConnect","enabled":true}`)
	if !st.AutoConnect {
		t.Fatal("autoConnect 应打开")
	}
	st = post("/api/settings", `{"key":"autoStart","enabled":true}`)
	if !st.AutoStart {
		t.Fatal("autoStart 应打开")
	}
	st = post("/api/share", `{"enabled":true}`)
	if !st.Share {
		t.Fatal("share 应打开")
	}
	st = post("/api/share", `{"enabled":false}`)
	if st.Share {
		t.Fatal("share 应关闭")
	}
}

// blockingProxy 模拟 Windows 写系统代理卡住（WinINet 通知久等）。
type blockingProxy struct {
	mu      sync.Mutex
	block   bool
	release chan struct{}
}

func (b *blockingProxy) Supported() bool { return true }
func (b *blockingProxy) Apply(addr string) error {
	b.mu.Lock()
	block := b.block
	b.mu.Unlock()
	if block {
		<-b.release
	}
	return nil
}
func (b *blockingProxy) Restore() error { return nil }

// 连接中关共享且后台重启卡住：开关请求必须立刻响应、立刻保存
// 为关，重启超时写 note，开关不回弹。2026-12-18 真机 0.1.14
// 「请求到了程序但开关没关掉」回归。
func TestShareOffWhileRestartStuck(t *testing.T) {
	dir := t.TempDir()
	proxy := &blockingProxy{release: make(chan struct{})}
	c := stubCore(t, Options{
		DataDir: dir, SystemProxy: proxy,
		RestartTimeout: 300 * time.Millisecond,
	})
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	if err := c.SetShare(true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "开共享重启完成", func() bool {
		return c.Status().State == StateConnected && c.Status().Share
	})
	// 让下一次重启卡在写系统代理。
	proxy.mu.Lock()
	proxy.block = true
	proxy.mu.Unlock()
	start := time.Now()
	if err := c.SetShare(false); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("关共享请求不应被重启卡住，耗时 %s", elapsed)
	}
	if c.Status().Share || readStateShare(t, dir) {
		t.Fatal("关共享应立刻保存为 false")
	}
	waitFor(t, "重启超时 note", func() bool {
		return strings.Contains(c.Status().Note, "等太久")
	})
	if c.Status().Share {
		t.Fatal("重启超时后开关不应回弹")
	}
	// 日志须记目标值，便于下次看请求到底要开还是关。
	found := false
	for _, line := range c.Logs() {
		if strings.Contains(line, "代理共享开关请求：目标=关") {
			found = true
		}
	}
	if !found {
		t.Fatal("日志应记录开关请求目标=关")
	}
	close(proxy.release)
}
