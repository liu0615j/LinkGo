package linkgocore

import (
	"encoding/json"
	"strings"
	"testing"
)

// 假数据：example.com + 假密码，不是真实节点。
const fakeSS = "ss://YWVzLTI1Ni1nY206ZmFrZS1wYXNzd29yZA==@example.com:8388#假节点A"
const fakeXHTTP = "vless://11111111-2222-3333-4444-555555555555@example.com:443?encryption=none&security=tls&type=xhttp&path=%2Fx#假XHTTP"

func TestSummarizeFake(t *testing.T) {
	out, err := Summarize(fakeSS + "\n" + fakeXHTTP)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "fake-password") || strings.Contains(out, "11111111") {
		t.Fatalf("摘要泄漏凭据：%s", out)
	}
	var sum profileSummary
	if err := json.Unmarshal([]byte(out), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.NodeCount != 2 || sum.UsableCount != 1 || sum.SkippedCount != 1 {
		t.Fatalf("计数不对：%+v", sum)
	}
}

func TestGenerateAndroidConfigFake(t *testing.T) {
	out, err := GenerateAndroidConfig(fakeSS, "global", "", true, "")
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatal(err)
	}
	inbounds, _ := cfg["inbounds"].([]any)
	if len(inbounds) != 2 {
		t.Fatalf("入站应为 tun+lan，实际 %v", inbounds)
	}
	first, _ := inbounds[0].(map[string]any)
	if first["type"] != "tun" {
		t.Fatalf("第一入站应为 tun：%v", first)
	}
	route, _ := cfg["route"].(map[string]any)
	if route["auto_detect_interface"] != true {
		t.Fatalf("route 应开 auto_detect_interface：%v", route)
	}
	if _, err := GenerateAndroidConfig(fakeXHTTP, "rule", "", false, ""); err == nil {
		t.Fatal("全部跳过时应报错")
	}
}

// 界面「自动选最快」必须传 "auto"：空 selectedTag 的约定是第一个
// 可用节点（与电脑版一致），安卓 0.1.21 及以前把空直接传下去，
// 界面说自动、实际连第一个节点。0.1.22 起界面空选时传 "auto"。
func TestGenerateAndroidConfigAutoDefault(t *testing.T) {
	selectorDefault := func(selected string) string {
		out, err := GenerateAndroidConfig(fakeSS, "rule", selected, false, "")
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal([]byte(out), &cfg); err != nil {
			t.Fatal(err)
		}
		for _, item := range cfg["outbounds"].([]any) {
			ob := item.(map[string]any)
			if ob["tag"] == "proxy" {
				return ob["default"].(string)
			}
		}
		t.Fatal("没有 proxy selector")
		return ""
	}
	if got := selectorDefault("auto"); got != "auto" {
		t.Fatalf("传 auto 时 selector default 应为 auto，实际 %q", got)
	}
	if got := selectorDefault(""); got == "auto" || got == "" {
		t.Fatalf("传空时 selector default 应为第一个节点 tag，实际 %q", got)
	}
}

// 0.1.26 深查清单：手动无 urltest、无 fallback、ipv4_only、
// dns-direct UDP、无 cache_file；自动仍保留 urltest。
func TestGenerateAndroidConfig026(t *testing.T) {
	gen := func(selected string) map[string]any {
		out, err := GenerateAndroidConfig(fakeSS, "global", selected, false, "/tmp/cache.db")
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal([]byte(out), &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	sumOut, err := Summarize(fakeSS)
	if err != nil {
		t.Fatal(err)
	}
	var sum profileSummary
	if err := json.Unmarshal([]byte(sumOut), &sum); err != nil {
		t.Fatal(err)
	}
	manual := gen(sum.Nodes[0].Tag)
	for _, item := range manual["outbounds"].([]any) {
		ob := item.(map[string]any)
		if ob["type"] == "urltest" {
			t.Fatalf("手动模式不应有 urltest: %v", ob)
		}
	}
	route := manual["route"].(map[string]any)
	if _, ok := route["default_network_strategy"]; ok {
		t.Fatal("不应有 default_network_strategy")
	}
	dns := manual["dns"].(map[string]any)
	if dns["strategy"] != "ipv4_only" {
		t.Fatalf("dns strategy 应 ipv4_only: %v", dns["strategy"])
	}
	for _, item := range dns["servers"].([]any) {
		srv := item.(map[string]any)
		if srv["tag"] == "dns-direct" && srv["type"] != "udp" {
			t.Fatalf("dns-direct 应为 udp: %v", srv)
		}
		// 0.1.27：dns-remote DoH 经节点 TLS 握手失败，改 TCP。
		if srv["tag"] == "dns-remote" {
			if srv["type"] != "tcp" || srv["server"] != "8.8.8.8" || srv["detour"] != "proxy" {
				t.Fatalf("dns-remote 应为 tcp 8.8.8.8 detour proxy: %v", srv)
			}
			if _, ok := srv["path"]; ok {
				t.Fatalf("dns-remote 不应有 path: %v", srv)
			}
		}
	}
	if exp, ok := manual["experimental"].(map[string]any); ok {
		if _, ok := exp["cache_file"]; ok {
			t.Fatal("安卓不应有 cache_file")
		}
	}
	auto := gen("auto")
	hasURLTest := false
	for _, item := range auto["outbounds"].([]any) {
		if item.(map[string]any)["type"] == "urltest" {
			hasURLTest = true
		}
	}
	if !hasURLTest {
		t.Fatal("自动模式应保留 urltest")
	}
}
