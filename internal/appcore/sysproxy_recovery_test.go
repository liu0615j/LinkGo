package appcore

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeInspectorProxy 是带读/写快照能力的假系统代理，语义对齐 Windows 实现：
// Apply 保存原值（残留按无代理算）、Restore 失败保留 applied 可重试。
type fakeInspectorProxy struct {
	mu         sync.Mutex
	state      ProxyState
	applied    bool
	saved      ProxyState
	restoreErr error
	setErr     error
}

func (f *fakeInspectorProxy) Supported() bool { return true }

func (f *fakeInspectorProxy) Apply(addr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.applied {
		f.saved = normalizeOriginal(f.state, addr)
	}
	f.state = ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: addr}
	f.applied = true
	return nil
}

func (f *fakeInspectorProxy) Restore() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.applied {
		return nil
	}
	if f.restoreErr != nil {
		return f.restoreErr
	}
	f.state = f.saved
	f.applied = false
	return nil
}

func (f *fakeInspectorProxy) CurrentProxy() (ProxyState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, nil
}

func (f *fakeInspectorProxy) SetProxyState(st ProxyState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.state = st
	return nil
}

func (f *fakeInspectorProxy) snapshot() ProxyState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func writeBackupFile(t *testing.T, dir string, original ProxyState, ourAddr string) {
	t.Helper()
	data, err := json.Marshal(proxyBackup{Original: original, OurAddr: ourAddr, SavedAt: "2026-12-17T00:00:00+08:00"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "proxy-backup.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func backupExists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "proxy-backup.json"))
	return err == nil
}

var otherProxyState = ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: "127.0.0.1:9999"}

func TestResidualRecoveryWithBackup(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	ourAddr := fmt.Sprintf("127.0.0.1:%d", port)
	writeBackupFile(t, dir, otherProxyState, ourAddr)
	fake := &fakeInspectorProxy{state: ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: ourAddr}}

	c := newTestCore(t, Options{DataDir: dir, MixedPort: port, SystemProxy: fake})
	if got := fake.snapshot(); got != otherProxyState {
		t.Fatalf("残留应按备份恢复原值, got %+v want %+v", got, otherProxyState)
	}
	if backupExists(dir) {
		t.Fatal("恢复成功后备份应删除")
	}
	if !strings.Contains(c.Status().Note, "已自动恢复系统代理") {
		t.Fatalf("面板应明示已恢复, note=%q", c.Status().Note)
	}
}

func TestResidualRecoveryWithoutBackupTurnsOff(t *testing.T) {
	port := freePort(t)
	ourAddr := fmt.Sprintf("127.0.0.1:%d", port)
	fake := &fakeInspectorProxy{state: ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: ourAddr}}

	c := newTestCore(t, Options{MixedPort: port, SystemProxy: fake})
	got := fake.snapshot()
	if got.Enabled {
		t.Fatalf("无备份残留应关掉系统代理开关, got %+v", got)
	}
	if got.Server != ourAddr {
		t.Fatalf("无备份时只关开关、保留服务器地址, got %+v", got)
	}
	if !strings.Contains(c.Status().Note, "已关掉残留的系统代理") {
		t.Fatalf("面板应明示已关掉残留, note=%q", c.Status().Note)
	}
}

func TestResidualRecoverySkipsWhenMixedPortListening(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	ourAddr := fmt.Sprintf("127.0.0.1:%d", port)
	writeBackupFile(t, dir, otherProxyState, ourAddr)
	residual := ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: ourAddr}
	fake := &fakeInspectorProxy{state: residual}

	c := newTestCore(t, Options{DataDir: dir, MixedPort: port, SystemProxy: fake})
	if got := fake.snapshot(); got != residual {
		t.Fatalf("mixed 端口有人监听时不应动系统代理, got %+v", got)
	}
	if !backupExists(dir) {
		t.Fatal("没恢复时备份应保留")
	}
	if !strings.Contains(c.Status().Note, "另一个") {
		t.Fatalf("面板应明示可能另一个实例在跑, note=%q", c.Status().Note)
	}
}

func TestStaleBackupClearedWhenProxyNotOurs(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	writeBackupFile(t, dir, ProxyState{EnableExists: true, Enabled: false}, fmt.Sprintf("127.0.0.1:%d", port))
	fake := &fakeInspectorProxy{state: otherProxyState}

	c := newTestCore(t, Options{DataDir: dir, MixedPort: port, SystemProxy: fake})
	if got := fake.snapshot(); got != otherProxyState {
		t.Fatalf("系统代理没指向我们时不应改动, got %+v", got)
	}
	if backupExists(dir) {
		t.Fatal("过期备份应清除")
	}
	if c.Status().Note != "" {
		t.Fatalf("无残留时不应有提示, note=%q", c.Status().Note)
	}
}

func TestResidualRecoveryFailureKeepsBackupAndWarns(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	ourAddr := fmt.Sprintf("127.0.0.1:%d", port)
	writeBackupFile(t, dir, otherProxyState, ourAddr)
	residual := ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: ourAddr}
	fake := &fakeInspectorProxy{state: residual, setErr: errors.New("注册表写不进去")}

	c := newTestCore(t, Options{DataDir: dir, MixedPort: port, SystemProxy: fake})
	if got := fake.snapshot(); got != residual {
		t.Fatalf("恢复失败时状态应原样, got %+v", got)
	}
	if !backupExists(dir) {
		t.Fatal("恢复失败应保留备份下次再试")
	}
	if !strings.Contains(c.Status().Note, "自动恢复失败") {
		t.Fatalf("面板应明示恢复失败与手动办法, note=%q", c.Status().Note)
	}
}

func TestConnectBacksUpProxyAndDisconnectClears(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	fake := &fakeInspectorProxy{state: otherProxyState}
	c := newTestCore(t, Options{
		DataDir: dir, MixedPort: port, SystemProxy: fake,
		EnginePath: writeStubEngine(t, ""), DisableRuleSets: true,
	})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	if !backupExists(dir) {
		t.Fatal("连接后应有系统代理原值备份（强杀/断电兜底）")
	}
	if got := fake.snapshot(); got.Server != fmt.Sprintf("127.0.0.1:%d", port) || !got.Enabled {
		t.Fatalf("连接后系统代理应指向我们, got %+v", got)
	}
	if err := c.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if got := fake.snapshot(); got != otherProxyState {
		t.Fatalf("断开应恢复原值, got %+v", got)
	}
	if backupExists(dir) {
		t.Fatal("正常恢复后备份应删除")
	}
}

func TestDisconnectRestoreFailureKeepsAppliedAndBackup(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	fake := &fakeInspectorProxy{state: otherProxyState}
	c := newTestCore(t, Options{
		DataDir: dir, MixedPort: port, SystemProxy: fake,
		EnginePath: writeStubEngine(t, ""), DisableRuleSets: true,
	})
	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.restoreErr = errors.New("注册表写不进去")
	fake.mu.Unlock()

	if err := c.Disconnect(); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if !st.SystemProxy.Applied {
		t.Fatal("恢复失败时应如实显示系统代理仍被接管")
	}
	if !strings.Contains(st.Note, "恢复系统代理失败") {
		t.Fatalf("面板应明示恢复失败, note=%q", st.Note)
	}
	if !backupExists(dir) {
		t.Fatal("恢复失败应保留备份")
	}

	// 修好后再次断开应能重试成功。
	fake.mu.Lock()
	fake.restoreErr = nil
	fake.mu.Unlock()
	if err := c.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if c.Status().SystemProxy.Applied {
		t.Fatal("重试恢复成功后不应再显示接管")
	}
	if got := fake.snapshot(); got != otherProxyState {
		t.Fatalf("重试后应恢复原值, got %+v", got)
	}
	if backupExists(dir) {
		t.Fatal("重试恢复成功后备份应删除")
	}
}

func TestConnectOverResidualDoesNotRestoreToDeadAddr(t *testing.T) {
	// 启动时 mixed 端口有人监听 -> 残留没恢复；监听者消失后用户直接连接，
	// 断开时不能把残留当原值恢复到死地址。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ourAddr := fmt.Sprintf("127.0.0.1:%d", port)
	fake := &fakeInspectorProxy{state: ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: ourAddr}}
	c := newTestCore(t, Options{
		MixedPort: port, SystemProxy: fake,
		EnginePath: writeStubEngine(t, ""), DisableRuleSets: true,
	})
	_ = ln.Close()

	if err := c.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	if err := c.Disconnect(); err != nil {
		t.Fatal(err)
	}
	got := fake.snapshot()
	if got.Enabled || got.Server == ourAddr {
		t.Fatalf("断开后不应恢复到残留死地址, got %+v", got)
	}
}

func TestIsOurProxyState(t *testing.T) {
	addr := "127.0.0.1:18080"
	cases := []struct {
		st   ProxyState
		want bool
	}{
		{ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: addr}, true},
		{ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: " " + addr + "; "}, true}, // 首尾空白与结尾分号可容忍
		{ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: addr + ";"}, true},
		{ProxyState{EnableExists: true, Enabled: false, ServerExists: true, Server: addr}, false},
		{ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: "http=" + addr + ";https=" + addr}, false},
		{ProxyState{EnableExists: true, Enabled: true, ServerExists: true, Server: "127.0.0.1:18081"}, false},
		{ProxyState{}, false},
	}
	for i, tc := range cases {
		if got := isOurProxyState(tc.st, addr); got != tc.want {
			t.Fatalf("case %d: isOurProxyState(%+v)=%v want %v", i, tc.st, got, tc.want)
		}
	}
	// normalizeOriginal：残留纠正为无代理，其它原样。
	if got := normalizeOriginal(cases[0].st, addr); got.Enabled || got.ServerExists {
		t.Fatalf("残留应纠正为无代理, got %+v", got)
	}
	if got := normalizeOriginal(otherProxyState, addr); got != otherProxyState {
		t.Fatalf("非残留原值应原样保留, got %+v", got)
	}
}

func TestLANShareAddrsArePrivateIPv4WithPort(t *testing.T) {
	for _, addr := range lanShareAddrs(18081) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || port != "18081" {
			t.Fatalf("共享地址格式不对: %q", addr)
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.To4() == nil || !ip.IsPrivate() || ip.IsLoopback() {
			t.Fatalf("共享地址应为私有 IPv4: %q", addr)
		}
	}
	// 状态接口始终带 shareAddrs 数组（可为空），面板不用判空崩。
	c := newTestCore(t, Options{})
	if c.Status().ShareAddrs == nil {
		t.Fatal("ShareAddrs 应为空数组而非 nil")
	}
}
