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

// 0.1.28 规则真分流：本地 .srs 路径传入时，规则模式 DNS 与路由
// 都引用 geosite-cn/geoip-cn 且为 local；全局/直连不引用；
// 路径只给一个报错不静默降级。
func TestGenerateAndroidConfigRuleSplit(t *testing.T) {
	gen := func(mode string) map[string]any {
		out, err := GenerateAndroidConfigWithRuleSets(fakeSS, mode, "auto", false,
			"/data/rulesets/geosite-cn.srs", "/data/rulesets/geoip-cn.srs")
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal([]byte(out), &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := gen("rule")
	route := cfg["route"].(map[string]any)
	ruleSets, _ := route["rule_set"].([]any)
	if len(ruleSets) != 2 {
		t.Fatalf("规则模式应有 2 个本地规则集: %v", route)
	}
	for _, item := range ruleSets {
		rs := item.(map[string]any)
		if rs["type"] != "local" || rs["format"] != "binary" {
			t.Fatalf("规则集应为 local binary: %v", rs)
		}
	}
	foundRoute := false
	for _, item := range route["rules"].([]any) {
		r := item.(map[string]any)
		if sets, ok := r["rule_set"].([]any); ok && len(sets) == 2 && r["outbound"] == "direct" {
			foundRoute = true
		}
	}
	if !foundRoute {
		t.Fatalf("路由应有 geosite+geoip 直连规则: %v", route["rules"])
	}
	if route["final"] != "proxy" {
		t.Fatalf("规则模式 final 应为 proxy: %v", route["final"])
	}
	dns := cfg["dns"].(map[string]any)
	foundDNS := false
	for _, item := range dns["rules"].([]any) {
		r := item.(map[string]any)
		if sets, ok := r["rule_set"].([]any); ok && len(sets) == 1 && sets[0] == "geosite-cn" && r["server"] == "dns-direct" {
			foundDNS = true
		}
	}
	if !foundDNS || dns["final"] != "dns-remote" {
		t.Fatalf("DNS 应国内直连、其余 dns-remote: %v", dns)
	}
	for _, mode := range []string{"global", "direct"} {
		c := gen(mode)
		r := c["route"].(map[string]any)
		if _, ok := r["rule_set"]; ok {
			t.Fatalf("%s 模式不应引用规则集: %v", mode, r)
		}
	}
	if _, err := GenerateAndroidConfigWithRuleSets(fakeSS, "rule", "auto", false, "/x/geosite-cn.srs", ""); err == nil {
		t.Fatal("规则集路径只给一个应报错")
	}
}

// 多条来源合并：删掉一条后传剩余条目，节点随之消失。
func TestSummarizeAndGenerateMulti(t *testing.T) {
	fakeB := "trojan://fake-password@b.example.com:443?sni=b.example.com#假节点B"
	both, _ := json.Marshal([]string{fakeSS, fakeB})
	out, err := SummarizeMulti(string(both))
	if err != nil {
		t.Fatal(err)
	}
	var sum profileSummary
	if err := json.Unmarshal([]byte(out), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.NodeCount != 2 || sum.UsableCount != 2 {
		t.Fatalf("合并计数不对：%+v", sum)
	}
	cfg, err := GenerateAndroidConfigMulti(string(both), "global", "auto", false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cfg, "假节点A") || !strings.Contains(cfg, "假节点B") {
		t.Fatal("合并配置应含两条来源的节点")
	}
	one, _ := json.Marshal([]string{fakeB})
	out, err = SummarizeMulti(string(one))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.NodeCount != 1 || sum.Nodes[0].Name != "假节点B" {
		t.Fatalf("删一条后应只剩另一条节点：%+v", sum)
	}
}
