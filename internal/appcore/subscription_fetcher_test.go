package appcore

import "testing"

// 连接后导入第二条订阅：抓取器必须知道自己地址、自己在运行、
// 以及连接前的原系统代理，选路才能把自己排最后（configimport
// 的 TestFetchRoutesOrder 覆盖顺序本身）。2026-12-31 真机回报
// 「只能导入一个链接，再导提示超时」。
func TestSubscriptionFetcherKnowsSelfAndOriginalProxy(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	c := newTestCore(t, Options{DataDir: dir, MixedPort: port})
	writeBackupFile(t, dir, otherProxyState, c.mixedAddr())

	// 没连接：知道自己地址和原代理，但不把自己加成兜底路，
	// 免得订阅链接发给占了同一端口的别的程序。
	f := c.subscriptionFetcher()
	if f.SelfProxyAddr != c.mixedAddr() {
		t.Errorf("SelfProxyAddr = %q，期望 %q", f.SelfProxyAddr, c.mixedAddr())
	}
	if f.SelfProxyRunning {
		t.Error("没连接时 SelfProxyRunning 应为 false")
	}
	if f.OriginalProxyServer != otherProxyState.Server {
		t.Errorf("OriginalProxyServer = %q，期望 %q", f.OriginalProxyServer, otherProxyState.Server)
	}

	// 已连接（系统代理已指向自己）：自己在运行，作最后一条路。
	c.mu.Lock()
	c.state = StateConnected
	c.proxyApplied = true
	c.mu.Unlock()
	f = c.subscriptionFetcher()
	if !f.SelfProxyRunning {
		t.Error("已连接时 SelfProxyRunning 应为 true")
	}
	if f.OriginalProxyServer != otherProxyState.Server {
		t.Errorf("已连接时 OriginalProxyServer = %q，期望 %q", f.OriginalProxyServer, otherProxyState.Server)
	}
}
