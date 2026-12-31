package configimport

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// 全部假数据：本地 httptest 服务器 + 假系统代理/假环境变量，
// 不访问外网、不用任何真实订阅链接。

func fakeSubscriptionBody() string {
	plain := "trojan://fake-password@a.example.com:443?sni=a.example.com#假节点A\n"
	return base64.StdEncoding.EncodeToString([]byte(plain))
}

func noEnv(string) string { return "" }

func TestParseWindowsProxyServer(t *testing.T) {
	cases := []struct {
		server, scheme, want string
	}{
		{"127.0.0.1:7890", "https", "http://127.0.0.1:7890"},
		{"http://127.0.0.1:7890", "http", "http://127.0.0.1:7890"},
		{"http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:7892", "https", "http://127.0.0.1:7891"},
		{"http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:7892", "http", "http://127.0.0.1:7890"},
		{"http=127.0.0.1:7890;socks=127.0.0.1:7892", "https", "http://127.0.0.1:7890"},
		{"socks=127.0.0.1:7892", "https", "socks5://127.0.0.1:7892"},
		{"ftp=127.0.0.1:7893", "https", ""},
		{"", "https", ""},
		{"没有端口", "https", ""},
		{"127.0.0.1:99999", "https", ""},
		{"http=坏地址;https=127.0.0.1:7891", "https", "http://127.0.0.1:7891"},
	}
	for _, c := range cases {
		got := parseWindowsProxyServer(c.server, c.scheme)
		gotStr := ""
		if got != nil {
			gotStr = got.String()
		}
		if gotStr != c.want {
			t.Errorf("parseWindowsProxyServer(%q, %q) = %q, 期望 %q", c.server, c.scheme, gotStr, c.want)
		}
	}
}

// fakeHTTPProxy 起一个假 HTTP 代理：收到绝对 URI 请求时直接回假订阅，
// 并记录请求行，证明请求确实经代理走了。
func fakeHTTPProxy(t *testing.T, seen *[]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.String())
		_, _ = w.Write([]byte(fakeSubscriptionBody()))
	}))
	t.Cleanup(server.Close)
	return server
}

func proxyAddr(server *httptest.Server) string {
	return strings.TrimPrefix(server.URL, "http://")
}

func TestFetchFollowsSystemProxy(t *testing.T) {
	var seen []string
	proxy := fakeHTTPProxy(t, &seen)
	fetcher := &Fetcher{
		getenv: noEnv,
		systemProxy: func() systemProxyState {
			return systemProxyState{enabled: true, server: proxyAddr(proxy)}
		},
	}
	// 目标是假域名：直连必然解析失败，能成功只可能是经代理。
	profile, err := fetcher.FetchSubscription(context.Background(),
		"http://sub.example.com/fake?token=fake-token")
	if err != nil {
		t.Fatalf("经系统代理抓取应成功: %v", err)
	}
	if len(profile.Nodes) != 1 {
		t.Errorf("应解析出 1 个假节点: %+v", profile.Nodes)
	}
	if len(seen) != 1 || !strings.Contains(seen[0], "sub.example.com") {
		t.Errorf("代理应收到绝对 URI 请求: %v", seen)
	}
}

func TestFetchEnvProxyBeatsSystemProxy(t *testing.T) {
	var envSeen, sysSeen []string
	envProxy := fakeHTTPProxy(t, &envSeen)
	sysProxy := fakeHTTPProxy(t, &sysSeen)
	fetcher := &Fetcher{
		getenv: func(name string) string {
			if name == "HTTP_PROXY" {
				return envProxy.URL
			}
			return ""
		},
		systemProxy: func() systemProxyState {
			return systemProxyState{enabled: true, server: proxyAddr(sysProxy)}
		},
	}
	if _, err := fetcher.FetchSubscription(context.Background(),
		"http://sub.example.com/fake"); err != nil {
		t.Fatalf("经环境变量代理抓取应成功: %v", err)
	}
	if len(envSeen) != 1 || len(sysSeen) != 0 {
		t.Errorf("环境变量代理应优先: env=%v sys=%v", envSeen, sysSeen)
	}
}

func TestFetchFallsBackToDirectWhenSystemProxyDead(t *testing.T) {
	// 找一个没人监听的端口当失效系统代理。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(fakeSubscriptionBody()))
	}))
	defer origin.Close()

	fetcher := &Fetcher{
		getenv: noEnv,
		systemProxy: func() systemProxyState {
			return systemProxyState{enabled: true, server: deadAddr}
		},
	}
	profile, err := fetcher.FetchSubscription(context.Background(),
		origin.URL+"/fake?token=fake-token")
	if err != nil {
		t.Fatalf("系统代理失效时应回退直连成功: %v", err)
	}
	if len(profile.Nodes) != 1 {
		t.Errorf("应解析出 1 个假节点: %+v", profile.Nodes)
	}
}

func TestFetchPACOnlyStaysDirect(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(fakeSubscriptionBody()))
	}))
	defer origin.Close()
	fetcher := &Fetcher{
		getenv:      noEnv,
		systemProxy: func() systemProxyState { return systemProxyState{pacOnly: true} },
	}
	if _, err := fetcher.FetchSubscription(context.Background(), origin.URL+"/fake"); err != nil {
		t.Fatalf("PAC-only 应保持直连并成功: %v", err)
	}
}

func TestFetchNoProxyMatchStaysDirect(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(fakeSubscriptionBody()))
	}))
	defer origin.Close()
	fetcher := &Fetcher{
		getenv: func(name string) string {
			switch name {
			case "HTTP_PROXY":
				return "http://127.0.0.1:1" // 死代理：若被使用必然失败
			case "NO_PROXY":
				return "127.0.0.1"
			}
			return ""
		},
		systemProxy: func() systemProxyState { return systemProxyState{} },
	}
	if _, err := fetcher.FetchSubscription(context.Background(), origin.URL+"/fake"); err != nil {
		t.Fatalf("NO_PROXY 豁免应直连成功: %v", err)
	}
}

func TestFetchErrorDoesNotLeakSubscriptionURL(t *testing.T) {
	// 死代理 + 直连也失败（假域名）：报错绝不带完整链接/token。
	fetcher := &Fetcher{
		getenv:  noEnv,
		Timeout: 2 * time.Second,
		systemProxy: func() systemProxyState {
			return systemProxyState{enabled: true, server: "127.0.0.1:1"}
		},
	}
	_, err := fetcher.FetchSubscription(context.Background(),
		"http://sub.invalid/fake?token=super-secret-fake-token")
	if err == nil {
		t.Fatal("应抓取失败")
	}
	if strings.Contains(err.Error(), "super-secret-fake-token") ||
		strings.Contains(err.Error(), "token=") {
		t.Errorf("报错不应带订阅 token: %v", err)
	}
}

// 选路顺序回归：连接后系统代理指向链行自己时，自己永远排最后。
// 2026-12-31 真机「只能导入一个链接，再导提示超时」就是先经
// 自己出去、节点到不了订阅服务器卡死的。
func TestFetchRoutesOrder(t *testing.T) {
	target, _ := url.Parse("https://sub.example.com/fake")
	routeStrings := func(routes []fetchRoute) string {
		parts := make([]string, 0, len(routes))
		for _, r := range routes {
			if r.proxy == nil {
				parts = append(parts, "direct")
			} else {
				parts = append(parts, r.proxy.String())
			}
		}
		return strings.Join(parts, " -> ")
	}
	sys := func(server string) func() systemProxyState {
		return func() systemProxyState {
			if server == "" {
				return systemProxyState{}
			}
			return systemProxyState{enabled: true, server: server}
		}
	}
	cases := []struct {
		name    string
		fetcher *Fetcher
		want    string
	}{
		{
			"已连接有原代理",
			&Fetcher{getenv: noEnv, systemProxy: sys("127.0.0.1:18080"),
				SelfProxyAddr: "127.0.0.1:18080", SelfProxyRunning: true,
				OriginalProxyServer: "127.0.0.1:7890"},
			"http://127.0.0.1:7890 -> direct -> http://127.0.0.1:18080",
		},
		{
			"已连接无原代理",
			&Fetcher{getenv: noEnv, systemProxy: sys("127.0.0.1:18080"),
				SelfProxyAddr: "127.0.0.1:18080", SelfProxyRunning: true},
			"direct -> http://127.0.0.1:18080",
		},
		{
			"外部代理且自己在运行",
			&Fetcher{getenv: noEnv, systemProxy: sys("127.0.0.1:7890"),
				SelfProxyAddr: "127.0.0.1:18080", SelfProxyRunning: true},
			"http://127.0.0.1:7890 -> direct -> http://127.0.0.1:18080",
		},
		{
			"无代理且自己在运行",
			&Fetcher{getenv: noEnv, systemProxy: sys(""),
				SelfProxyAddr: "127.0.0.1:18080", SelfProxyRunning: true},
			"direct -> http://127.0.0.1:18080",
		},
		{
			"无代理且自己没运行不加自己",
			&Fetcher{getenv: noEnv, systemProxy: sys(""),
				SelfProxyAddr: "127.0.0.1:18080"},
			"direct",
		},
		{
			"环境变量指向自己也排最后",
			&Fetcher{
				getenv: func(name string) string {
					if name == "HTTPS_PROXY" {
						return "http://localhost:18080"
					}
					return ""
				},
				systemProxy:         sys("127.0.0.1:7891"),
				SelfProxyAddr:       "127.0.0.1:18080",
				SelfProxyRunning:    true,
				OriginalProxyServer: "127.0.0.1:7890",
			},
			"http://127.0.0.1:7890 -> direct -> http://localhost:18080",
		},
	}
	for _, c := range cases {
		if got := routeStrings(c.fetcher.fetchRoutes(target)); got != c.want {
			t.Errorf("%s: 选路 = %s，期望 %s", c.name, got, c.want)
		}
	}
}

// 已连接导入第二条：先走连接前的原代理，自己那条路根本不碰。
func TestFetchSecondSubscriptionUsesOriginalProxyNotSelf(t *testing.T) {
	var originalSeen, selfSeen []string
	original := fakeHTTPProxy(t, &originalSeen)
	self := fakeHTTPProxy(t, &selfSeen)
	fetcher := &Fetcher{
		getenv:              noEnv,
		SelfProxyAddr:       proxyAddr(self),
		SelfProxyRunning:    true,
		OriginalProxyServer: proxyAddr(original),
		systemProxy: func() systemProxyState {
			return systemProxyState{enabled: true, server: proxyAddr(self)}
		},
	}
	profile, err := fetcher.FetchSubscription(context.Background(),
		"http://sub.example.com/second?token=fake-token")
	if err != nil {
		t.Fatalf("第二条订阅应经原代理导入成功: %v", err)
	}
	if len(profile.Nodes) != 1 {
		t.Errorf("应解析出 1 个假节点: %+v", profile.Nodes)
	}
	if len(originalSeen) != 1 {
		t.Errorf("原代理应收到请求: %v", originalSeen)
	}
	if len(selfSeen) != 0 {
		t.Errorf("不该先经链行自己抓订阅: %v", selfSeen)
	}
}

// 第一条路卡住不回话：到它那份时间就换直连，不吃光总超时。
func TestFetchHangingProxyFallsBackToDirect(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer proxy.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(fakeSubscriptionBody()))
	}))
	defer origin.Close()

	fetcher := &Fetcher{
		getenv:  noEnv,
		Timeout: 900 * time.Millisecond,
		systemProxy: func() systemProxyState {
			return systemProxyState{enabled: true, server: proxyAddr(proxy)}
		},
	}
	start := time.Now()
	profile, err := fetcher.FetchSubscription(context.Background(), origin.URL+"/fake")
	if err != nil {
		t.Fatalf("代理卡住时应换直连成功: %v", err)
	}
	if len(profile.Nodes) != 1 {
		t.Errorf("应解析出 1 个假节点: %+v", profile.Nodes)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("换路太慢，用了 %s", elapsed)
	}
}

// 代理返回 502 或拦截页坏内容：换直连能拿到真订阅。
func TestFetchProxyBadResponseFallsBackToDirect(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"502", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "bad gateway", http.StatusBadGateway)
		}},
		{"坏内容", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<html>blocked</html>"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := httptest.NewServer(tc.handler)
			defer proxy.Close()
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(fakeSubscriptionBody()))
			}))
			defer origin.Close()
			fetcher := &Fetcher{
				getenv: noEnv,
				systemProxy: func() systemProxyState {
					return systemProxyState{enabled: true, server: proxyAddr(proxy)}
				},
			}
			profile, err := fetcher.FetchSubscription(context.Background(), origin.URL+"/fake")
			if err != nil {
				t.Fatalf("代理%s时应换直连成功: %v", tc.name, err)
			}
			if len(profile.Nodes) != 1 {
				t.Errorf("应解析出 1 个假节点: %+v", profile.Nodes)
			}
		})
	}
}

// 404 是链接本身的问题：不换路反复请求同一条链接。
func TestFetch404DoesNotRetryOtherRoutes(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer proxy.Close()
	originHits := 0
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits++
		_, _ = w.Write([]byte(fakeSubscriptionBody()))
	}))
	defer origin.Close()
	fetcher := &Fetcher{
		getenv: noEnv,
		systemProxy: func() systemProxyState {
			return systemProxyState{enabled: true, server: proxyAddr(proxy)}
		},
	}
	_, err := fetcher.FetchSubscription(context.Background(), origin.URL+"/fake")
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("应报 404，得到 %v", err)
	}
	if originHits != 0 {
		t.Errorf("404 不该再直连重试，origin 被请求 %d 次", originHits)
	}
}
